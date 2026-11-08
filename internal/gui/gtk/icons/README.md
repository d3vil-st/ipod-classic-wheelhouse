# wheelhouse's application icon

`wheelhouse.svg` here is embedded into the GTK front end (icon.go) and shown
on the welcome page and as the window/app icon (installed at startup into a
private icon-theme folder, so GTK renders it sharp at any size). It is
single-colour line art, also installed under a `-symbolic` name so GTK
recolours it to the theme (white on dark, black on light). Without it the
GUI falls back to the theme's `multimedia-player-symbolic`.

Source: https://www.svgrepo.com/svg/423350/ipod
License: CC0 1.0 (public domain dedication), as listed on svgrepo — no
attribution required; credited here anyway.
