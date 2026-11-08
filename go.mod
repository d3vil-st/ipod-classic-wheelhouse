module github.com/d3vil-st/ipod-classic-wheelhouse

go 1.24.0

// No external wInd3x dependency: the DFU/exploit/decrypt subset is ported
// directly into internal/device. cgo for libusb-1.0 will
// land with M2.

require (
	github.com/godbus/dbus/v5 v5.1.0
	github.com/klauspost/compress v1.18.0
)
