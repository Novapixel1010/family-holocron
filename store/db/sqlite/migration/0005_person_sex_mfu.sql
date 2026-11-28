-- Sex is now strictly M (male), F (female) or U (unknown); the former X ("other")
-- becomes U. The application rejects any other value with 400 Bad Request.
UPDATE person SET sex = 'U' WHERE sex NOT IN ('M', 'F', 'U');
