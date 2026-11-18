// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"bytes"
	"embed"
	"os"
	"path/filepath"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
)

//go:embed icons
var icons embed.FS

// fallbackIcon is used when no app icon is embedded (icons/README.md).
const fallbackIcon = "multimedia-player-symbolic"

// installIcon makes the embedded icons available under the app's names:
// icons/tile.svg (the iPod on a light rounded square, the same as
// packaging/linux's) as AppID, the app and window icon, which has to read
// on a dark dock as on a light one; icons/wheelhouse.svg, the bare line
// art, as AppID+"-symbolic", for the welcome page's header: GTK recolours
// a -symbolic icon with the theme's foreground, so it reads on dark and
// light themes alike. Both are written once into a private hicolor tree
// under the user's cache dir, which is added to the display's icon theme,
// so GTK renders the SVGs at whatever size a widget asks for. It returns
// the name to use inside the app.
func installIcon() string {
	tile, err := icons.ReadFile("icons/tile.svg")
	if err != nil {
		return fallbackIcon
	}
	art, err := icons.ReadFile("icons/wheelhouse.svg")
	if err != nil {
		return fallbackIcon
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return fallbackIcon
	}
	root := filepath.Join(cache, "wheelhouse", "icons")
	dir := filepath.Join(root, "hicolor", "scalable", "apps")
	for name, svg := range map[string][]byte{AppID: tile, AppID + "-symbolic": art} {
		path := filepath.Join(dir, name+".svg")
		if have, err := os.ReadFile(path); err != nil || !bytes.Equal(have, svg) {
			if os.MkdirAll(dir, 0o755) != nil || os.WriteFile(path, svg, 0o644) != nil {
				return fallbackIcon
			}
		}
	}
	theme := ui.IconThemeGetForDisplay(ui.DisplayGetDefault())
	theme.AddSearchPath(root)
	if !theme.HasIcon(AppID + "-symbolic") {
		return fallbackIcon
	}
	ui.WindowSetDefaultIconName(AppID)
	return AppID + "-symbolic"
}
