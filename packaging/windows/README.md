# Windows packaging

`wheelhouse.ico` is the app icon, rendered from `wheelhouse.svg` (CC0, see
`internal/gui/gtk/icons/README.md`) with ImageMagick:

```sh
magick -background none -density 384 packaging/windows/wheelhouse.svg \
    -define icon:auto-resize=256,64,48,40,32,24,20,16 packaging/windows/wheelhouse.ico
```

`tools/winres` links it into `wheelhouse.exe`, with the manifest and the
version information.
