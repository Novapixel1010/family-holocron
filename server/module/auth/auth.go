// Package auth implements first-admin setup, sign-in, cookie sessions and user management.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// CookieName is the session cookie.
const CookieName = "holocron_session"

// MinPasswordLength is enforced on setup, create and change.
const MinPasswordLength = 8

// Module is the auth domain module.
type Module struct {
	Store         *store.Store
	Logger        *slog.Logger
	SessionTTL    time.Duration
	SecureCookies bool
	limiter       *limiter
	// BcryptCost may be lowered in tests.
	BcryptCost int
	dummyOnce  sync.Once
	dummy      []byte
}

func (m *Module) dummyHash() []byte {
	m.dummyOnce.Do(func() {
		m.dummy, _ = bcrypt.GenerateFromPassword([]byte("holocron-timing-equaliser"), m.BcryptCost)
	})
	return m.dummy
}

// New creates the module.
func New(s *store.Store, logger *slog.Logger, ttl time.Duration, secure bool) *Module {
	return &Module{Store: s, Logger: logger, SessionTTL: ttl, SecureCookies: secure, limiter: newLimiter(10, 15*time.Minute), BcryptCost: bcrypt.DefaultCost}
}

// HashPassword hashes a password with bcrypt.
func (m *Module) HashPassword(pw string) (string, error) {
	if len(pw) < MinPasswordLength {
		return "", store.Invalid("password", "must be at least 8 characters")
	}
	if len(pw) > 72 {
		return "", store.Invalid("password", "must be at most 72 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), m.BcryptCost)
	return string(h), err
}

// HashToken returns the stored form of a session token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Middleware resolves the session cookie and attaches the user to the request context.
func (m *Module) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// "Authorization: Bearer fh_pat_…" takes precedence over the cookie.
		if token, ok := bearerToken(r); ok {
			ctx, err := m.authenticateAccessToken(r.Context(), token)
			if err != nil {
				w.Header().Set("WWW-Authenticate", `Bearer realm="family-holocron"`)
				apiutil.WriteError(w, m.Logger, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		c, err := r.Cookie(CookieName)
		if err == nil && c.Value != "" {
			th := HashToken(c.Value)
			sess, u, err := m.Store.GetSession(r.Context(), th)
			if err == nil && u.Status == store.UserActive {
				if time.Since(sess.LastSeenAt) > 5*time.Minute {
					_ = m.Store.TouchSession(r.Context(), th)
				}
				r = r.WithContext(apiutil.WithUser(r.Context(), u, th))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Auth routes, modeled on usememos/memos. Local sign-in, OAuth/OIDC callbacks and
// identity providers share the /api/v1/auth and /api/v1/identity-providers namespaces,
// so adding single sign-on later is purely additive: no existing URL changes.
const (
	RouteSetup          = "POST /api/v1/auth/setup"
	RouteSignIn         = "POST /api/v1/auth/signin"          // local username/email + password
	RouteSignOut        = "POST /api/v1/auth/signout"         // clear the session cookie
	RouteMe             = "GET /api/v1/auth/me"               // current user, incl. mustChangePassword
	RouteUpdateMe       = "PATCH /api/v1/auth/me"             // own display name / email
	RouteChangePassword = "POST /api/v1/auth/change-password" // local password; clears mustChangePassword
	// Reserved for identity providers (OIDC / OAuth2); see identityProviders and oauthCallback.
	RouteOAuthCallback     = "GET /api/v1/auth/oauth/callback"
	RouteIdentityProviders = "GET /api/v1/identity-providers"
)

// Register mounts auth routes.
func (m *Module) Register(rt *apiutil.Router) {
	rt.Handle(RouteSetup, apiutil.Public, m.setup)
	rt.Handle(RouteSignIn, apiutil.Public, m.signIn)
	rt.Handle(RouteSignOut, apiutil.Public, m.signOut)
	rt.Handle(RouteMe, apiutil.Viewer, m.me)
	rt.Handle(RouteUpdateMe, apiutil.Viewer, m.updateMe)
	rt.Handle(RouteChangePassword, apiutil.Viewer, m.changePassword)
	rt.Handle(RouteIdentityProviders, apiutil.Public, m.identityProviders)
	rt.Handle(RouteOAuthCallback, apiutil.Public, m.oauthCallback)
	rt.Handle(RouteListAccessTokens, apiutil.Viewer, m.listAccessTokens)
	rt.Handle(RouteCreateAccessToken, apiutil.Viewer, m.createAccessToken)
	rt.Handle(RouteDeleteAccessToken, apiutil.Viewer, m.deleteAccessToken)
	rt.Handle("GET /api/v1/users", apiutil.Viewer, m.listUsers)
	rt.Handle("POST /api/v1/users", apiutil.Admin, m.createUser)
	rt.Handle("PATCH /api/v1/users/{id}", apiutil.Admin, m.updateUser)
}

// Credentials is the body of first-admin setup and sign-in (the identifier
// may be a username or an email address when signing in).
type Credentials struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
}

// @Summary		Create the first admin
// @Description	One-time setup of a fresh instance: creates the first admin account and signs it in (sets the session cookie). No sign-in required.
// @Tags			Auth
// @Accept		json
// @Produce		json
// @Param			body	body	auth.Credentials	true	"Username, password, display name and email"
// @Success		201	{object}	store.User
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		409	{object}	apiutil.ErrorResponse	"Setup already completed"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Router			/v1/auth/setup [post]
func (m *Module) setup(w http.ResponseWriter, r *http.Request) error {
	var in Credentials
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	hash, err := m.HashPassword(in.Password)
	if err != nil {
		return err
	}
	u, err := m.Store.CreateFirstAdmin(r.Context(), &store.User{Username: in.Username, DisplayName: in.DisplayName, Email: in.Email, PasswordHash: hash})
	if err != nil {
		return err
	}
	if err := m.startSession(w, r, u); err != nil {
		return err
	}
	return apiutil.Created(w, u)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// PasswordChangeRoutes are the only non-public routes a user with a temporary
// password may call; the router answers everything else with 403 password_change_required.
var PasswordChangeRoutes = []string{RouteMe, RouteChangePassword, RouteSignOut}

// identityProviders lists configured identity providers for the sign-in screen.
// None exist yet; the route is reserved so the client can rely on it.
//
// @Summary		List identity providers
// @Description	Reserved for single sign-on (OIDC / OAuth2). Always an empty list for now. No sign-in required.
// @Tags			Auth
// @Produce		json
// @Success		200	{array}	object
// @Router			/v1/identity-providers [get]
func (m *Module) identityProviders(w http.ResponseWriter, r *http.Request) error {
	return apiutil.OK(w, []any{})
}

// oauthCallback is reserved for identity-provider redirects (OIDC / OAuth2).
//
// @Summary		Identity-provider callback
// @Description	Reserved for single sign-on redirects. Not implemented yet. No sign-in required.
// @Tags			Auth
// @Produce		json
// @Success		200	{object}	store.User
// @Failure		501	{object}	apiutil.ErrorResponse	"Single sign-on is not configured"
// @Router			/v1/auth/oauth/callback [get]
func (m *Module) oauthCallback(w http.ResponseWriter, r *http.Request) error {
	return apiutil.Errorf(http.StatusNotImplemented, "identity_provider_unavailable", "Single sign-on is not configured on this server.")
}

// @Summary		Sign in
// @Description	Signs in with a username or email address and a password and sets the HttpOnly session cookie. The response includes mustChangePassword. No sign-in required.
// @Tags			Auth
// @Accept		json
// @Produce		json
// @Param			body	body	auth.Credentials	true	"username (or email) and password"
// @Success		200	{object}	store.User
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Incorrect username or password"
// @Failure		403	{object}	apiutil.ErrorResponse	"Account disabled"
// @Failure		429	{object}	apiutil.ErrorResponse	"Too many failed attempts"
// @Router			/v1/auth/signin [post]
func (m *Module) signIn(w http.ResponseWriter, r *http.Request) error {
	var in Credentials
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	key := clientIP(r) + "|" + strings.ToLower(strings.TrimSpace(in.Username))
	if !m.limiter.allow(key) {
		return apiutil.Errorf(http.StatusTooManyRequests, "rate_limited", "Too many failed sign-in attempts. Please wait a few minutes and try again.")
	}
	invalid := apiutil.Errorf(http.StatusUnauthorized, "invalid_credentials", "Incorrect username or password.")
	// The identifier may be a username or an email address.
	u, err := m.Store.GetUserByUsername(r.Context(), in.Username)
	if errors.Is(err, store.ErrNotFound) && strings.Contains(in.Username, "@") {
		u, err = m.Store.GetUserByEmail(r.Context(), in.Username)
	}
	// Accounts without a local password (identity-provider accounts) can't sign in here;
	// answer exactly like a wrong password so account types aren't revealed.
	if err == nil && u.PasswordHash == "" {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		// Spend comparable time to avoid user enumeration by timing.
		_ = bcrypt.CompareHashAndPassword(m.dummyHash(), []byte(in.Password))
		m.limiter.fail(key)
		return invalid
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)) != nil {
		m.limiter.fail(key)
		return invalid
	}
	if u.Status != store.UserActive {
		return apiutil.Errorf(http.StatusForbidden, "disabled", "This account has been disabled. Ask an administrator for help.")
	}
	m.limiter.reset(key)
	if err := m.startSession(w, r, u); err != nil {
		return err
	}
	return apiutil.OK(w, u)
}

func (m *Module) startSession(w http.ResponseWriter, r *http.Request, u *store.User) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	if err := m.Store.CreateSession(r.Context(), &store.Session{
		TokenHash: HashToken(token), UserID: u.ID, CreatedAt: now, ExpiresAt: now.Add(m.SessionTTL), LastSeenAt: now, UserAgent: r.UserAgent(),
	}); err != nil {
		return err
	}
	_ = m.Store.DeleteExpiredSessions(r.Context())
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: token, Path: "/", HttpOnly: true, Secure: m.SecureCookies,
		SameSite: http.SameSiteLaxMode, Expires: now.Add(m.SessionTTL),
	})
	return nil
}

// @Summary		Sign out
// @Description	Ends the current browser session and clears the cookie. Has no effect on access tokens. No sign-in required.
// @Tags			Auth
// @Produce		json
// @Success		204	"No Content"
// @Router			/v1/auth/signout [post]
func (m *Module) signOut(w http.ResponseWriter, r *http.Request) error {
	if th := apiutil.SessionFrom(r.Context()); th != "" {
		if err := m.Store.DeleteSession(r.Context(), th); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", HttpOnly: true, Secure: m.SecureCookies, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	return apiutil.NoContent(w)
}

// @Summary		Current user
// @Description	Returns the signed-in user (or the owner of the access token). Requires any signed-in user (viewer or above).
// @Tags			Auth
// @Produce		json
// @Success		200	{object}	store.User
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/auth/me [get]
func (m *Module) me(w http.ResponseWriter, r *http.Request) error {
	return apiutil.OK(w, apiutil.UserFrom(r.Context()))
}

// ProfileUpdate is a partial update of the caller's own profile.
type ProfileUpdate struct {
	DisplayName *string `json:"displayName"`
	Email       *string `json:"email"`
}

// @Summary		Update own profile
// @Description	Changes the caller's display name and/or email. Requires any signed-in user (viewer or above).
// @Tags			Auth
// @Accept		json
// @Produce		json
// @Param			body	body	auth.ProfileUpdate	true	"Fields to change"
// @Success		200	{object}	store.User
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/auth/me [patch]
func (m *Module) updateMe(w http.ResponseWriter, r *http.Request) error {
	var in ProfileUpdate
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	u := apiutil.UserFrom(r.Context())
	out, err := m.Store.UpdateUser(r.Context(), u.Actor(), u.ID, store.UpdateUser{DisplayName: in.DisplayName, Email: in.Email})
	if err != nil {
		return err
	}
	return apiutil.OK(w, out)
}

// changePassword changes the caller's local password and clears mustChangePassword.
// It checks the current password, the length rules, and that the new one differs.
//
// @Summary		Change own password
// @Description	Checks the current password and replaces it (8–72 characters, different from the current one). Clears mustChangePassword and signs out the caller's other browser sessions. Requires any signed-in user (viewer or above).
// @Tags			Auth
// @Accept		json
// @Produce		json
// @Param			body	body	auth.ChangePasswordRequest	true	"Current and new password"
// @Success		200	{object}	store.User
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request, or the account has no local password"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/auth/change-password [post]
func (m *Module) changePassword(w http.ResponseWriter, r *http.Request) error {
	var in ChangePasswordRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	u := apiutil.UserFrom(r.Context())
	if u.PasswordHash == "" {
		return apiutil.Errorf(http.StatusBadRequest, "no_local_password", "This account signs in with an identity provider and has no password to change here.")
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.CurrentPassword)) != nil {
		return &store.ValidationError{Message: "Your current password is incorrect.", Fields: map[string]string{"currentPassword": "is incorrect"}}
	}
	if in.NewPassword == in.CurrentPassword {
		return &store.ValidationError{Message: "Choose a new password that is different from your current one.",
			Fields: map[string]string{"newPassword": "must be different from your current password"}}
	}
	hash, err := m.HashPassword(in.NewPassword)
	if err != nil {
		var ve *store.ValidationError
		if errors.As(err, &ve) {
			return &store.ValidationError{Message: "New password " + ve.Fields["password"] + ".", Fields: map[string]string{"newPassword": ve.Fields["password"]}}
		}
		return err
	}
	cleared := false
	updated, err := m.Store.UpdateUser(r.Context(), u.Actor(), u.ID, store.UpdateUser{PasswordHash: &hash, MustChangePassword: &cleared})
	if err != nil {
		return err
	}
	// Sign out other devices; this session stays signed in.
	if err := m.Store.DeleteUserSessions(r.Context(), u.ID, apiutil.SessionFrom(r.Context())); err != nil {
		return err
	}
	return apiutil.OK(w, updated)
}

// @Summary		List users
// @Description	All accounts, for attribution and user management. Emails are only shown to admins. Requires any signed-in user (viewer or above).
// @Tags			Users
// @Produce		json
// @Success		200	{array}	store.User
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/users [get]
func (m *Module) listUsers(w http.ResponseWriter, r *http.Request) error {
	users, err := m.Store.ListUsers(r.Context())
	if err != nil {
		return err
	}
	if users == nil {
		users = []*store.User{}
	}
	// Non-admins only need names for attribution; hide emails.
	if apiutil.UserFrom(r.Context()).Role != store.RoleAdmin {
		for _, u := range users {
			u.Email = ""
		}
	}
	return apiutil.OK(w, users)
}

// @Summary		Create a user
// @Description	Creates an account. Set mustChangePassword to make the password temporary: the user must change it at their next sign-in. Requires the admin role.
// @Tags			Users
// @Accept		json
// @Produce		json
// @Param			body	body	auth.CreateUserRequest	true	"The new account"
// @Success		201	{object}	store.User
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/users [post]
func (m *Module) createUser(w http.ResponseWriter, r *http.Request) error {
	var in CreateUserRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	hash, err := m.HashPassword(in.Password)
	if err != nil {
		return err
	}
	u, err := m.Store.CreateUser(r.Context(), apiutil.ActorFrom(r.Context()), &store.User{
		Username: in.Username, DisplayName: in.DisplayName, Email: in.Email, PasswordHash: hash, Role: in.Role,
		MustChangePassword: in.MustChangePassword,
	})
	if err != nil {
		return err
	}
	return apiutil.Created(w, u)
}

// @Summary		Update a user
// @Description	Changes role, status, profile or password. A new password signs the user out everywhere; with mustChangePassword it is temporary. Requires the admin role.
// @Tags			Users
// @Accept		json
// @Produce		json
// @Param			id	path	int	true	"User ID"
// @Param			body	body	auth.UpdateUserRequest	true	"Fields to change"
// @Success		200	{object}	store.User
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"User not found"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/users/{id} [patch]
func (m *Module) updateUser(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	var in UpdateUserRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	upd := store.UpdateUser{DisplayName: in.DisplayName, Email: in.Email, Role: in.Role, Status: in.Status, MustChangePassword: in.MustChangePassword}
	if in.Password != nil && *in.Password != "" {
		hash, err := m.HashPassword(*in.Password)
		if err != nil {
			return err
		}
		upd.PasswordHash = &hash
		if upd.MustChangePassword == nil {
			regular := false
			upd.MustChangePassword = &regular
		}
	}
	u, err := m.Store.UpdateUser(r.Context(), apiutil.ActorFrom(r.Context()), id, upd)
	if err != nil {
		return err
	}
	if upd.PasswordHash != nil {
		_ = m.Store.DeleteUserSessions(r.Context(), id, apiutil.SessionFrom(r.Context()))
	}
	return apiutil.OK(w, u)
}

// ChangePasswordRequest is the body of POST /auth/change-password.
type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

// CreateUserRequest is the body of POST /users.
type CreateUserRequest struct {
	Credentials
	Role store.Role `json:"role" enums:"admin,editor,viewer"`
	// MustChangePassword marks the password as temporary: the user must change it at first sign-in.
	MustChangePassword bool `json:"mustChangePassword"`
}

// UpdateUserRequest is the body of PATCH /users/{id}; omitted fields are unchanged.
type UpdateUserRequest struct {
	DisplayName *string           `json:"displayName"`
	Email       *string           `json:"email"`
	Role        *store.Role       `json:"role" enums:"admin,editor,viewer"`
	Status      *store.UserStatus `json:"status" enums:"active,disabled"`
	Password    *string           `json:"password"`
	// MustChangePassword with a new password marks it temporary; a new password
	// without it is a regular password (and clears any earlier requirement).
	MustChangePassword *bool `json:"mustChangePassword"`
}

// limiter is a small in-memory failure counter for sign-in attempts.
type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) prune(key string) []time.Time {
	cut := time.Now().Add(-l.window)
	h := l.hits[key]
	i := 0
	for i < len(h) && h[i].Before(cut) {
		i++
	}
	h = h[i:]
	if len(h) == 0 {
		delete(l.hits, key)
	} else {
		l.hits[key] = h
	}
	return h
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prune(key)) < l.max
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits[key] = append(l.prune(key), time.Now())
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}
