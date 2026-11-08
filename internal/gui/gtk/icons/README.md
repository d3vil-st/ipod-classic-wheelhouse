# WheelHouse's application icon

`wheelhouse.svg` here is the line art, embedded into the GTK front end
(icon.go) and shown on the welcome page. It is single-colour, installed at
startup into a private icon-theme folder under a `-symbolic` name, so GTK
renders it sharp at any size and recolours it to the theme (white on dark,
black on light). Without it the GUI falls back to the theme's
`multimedia-player-symbolic`.

`tile.svg` is the app and window icon: the same iPod, filled in, on a light
rounded square, so it reads on a dark dock as on a light one. It is a copy
of `packaging/linux/io.github.d3vil_st.wheelhouse.svg`, which the Flatpak
and the snap install (go:embed can't reach it there; `TestTileIsPackaged`
keeps the two the same). The Windows and macOS icons
(`packaging/windows/wheelhouse.svg`, `packaging/macos/AppIcon.svg`) are
the same tile with the line art, at their platforms' sizes.

Source: https://www.svgrepo.com/svg/423350/ipod
License: CC0 1.0 (public domain dedication), as listed on svgrepo — no
attribution required; credited here anyway.
