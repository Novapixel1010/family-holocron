// Web half of the WHCC Albums plugin (see ../plugin.go). Slots appear only while the
// server reports the "whcc" plugin as enabled in Settings → Plugins.
import { registerWebPlugin } from "@/plugins/registry";
import { AlbumsPage } from "./AlbumsPage";
import { WhccSettings } from "./WhccSettings";

registerWebPlugin({
  id: "whcc",
  nav: [{ id: "albums", label: "Print albums", icon: "❒", order: 50, path: "albums", component: AlbumsPage }],
  settingsSections: [{ id: "whcc", label: "WHCC printing", order: 50, adminOnly: true, component: WhccSettings }],
});
