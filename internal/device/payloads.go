// SPDX-License-Identifier: GPL-3.0-or-later
//
// wInd3x credits
// --------------
// The two payload blobs below are the BYTE-FOR-BYTE outputs of wInd3x's
// own payload assembly for the Nano3G/Classic parameters (ep ParametersForKind
// [devices.Nano3]) — produced by linking against upstream wInd3x
// <https://github.com/freemyipod/wInd3x> (Copyright 2022 q3k,
// user890104, with help from zizzy and d42; GPL-2.0-or-later) and
// dumping the result. All credit for the recovery-entry design and the
// ARM payloads belongs to the wInd3x authors. The iPod Classic
// 6G/6.5G/7G shares the Nano3G DFU USB IDs and recovery entry points,
// so the Nano3G payloads apply unchanged (confirmed by wInd3x's
// ClassicA/B/C mapping -> &epNano3G{}).

package device

import "encoding/base64"

// Device / recovery-entry parameters (epNano3G, from wInd3x).
const (
	USBVendorID    uint16 = 0x05AC
	USBProductDFU  uint16 = 0x1223 // Nano3G / Classic in DFU
	DFUBufAddr     uint32 = 0x22028220
	ExecAddr       uint32 = 0x220284A8
	PrefixLen             = int(ExecAddr - DFUBufAddr) // 0x288

	ProductStringHaxed = "haxed dfu"
	MaxPayloadBytes      = 0x400
)

// SetupPacket is the trigger setup packet. First four bytes also parse
// as the ARM instruction `b 0x220284a8` that transfers control to the
// uploaded payload.
var SetupPacket = []byte{0xa0, 0xfe, 0xff, 0xea, 0x06, 0x00, 0x00, 0x00}

// HaxdfuN3GPayload is the recovery-entry payload that haxes the DFU
// string descriptor (304 bytes, byte-identical to upstream wInd3x's
// haxeddfu.Payload for Nano3G).
var HaxdfuN3GPayload = mustDecode(
	"9OCf5T7/L+HwAJ/lAACQ5ewQn+UBAIDg6BCf5QAg0eUAMNHlADDA5QEQgeIBAIDiASBC4gAAUuP4" +
		"//8aFQAA6gTQTeIA4I3lsECf5QAQlOU4B5HlLACQ5awQn+UAEIHgqCCf5TL/L+GQAJ/lAACQ5QEQ" +
		"oOMsEIDllBCf5TQQgOUAEKDjMBCA5QDgneUE0I3iAACg4x7/L+F4AJ/leBCf5Xggn+UAMNHlADDA" +
		"5QEQgeIBAIDiASBC4gAAUuP4//8aOACf5QAAkOVIEJ/lKBCA5UwAn+VAEKDjSCCf5TL/L+FE4J/l" +
		"Hv8v4RQDaABhAHgAZQBkACAAZABmAHUAGAQAIPj/AyJ7AQAAkIUCIgAIAADECgAgMS4wAADYAyLo" +
		"hAIiAAEAAAAAACBAqgAg1EgAIA==")

// DecryptN3GPayload is the recovery-entry payload that decrypts a 0x40
// ciphertext block with the on-chip AES engine, zero IV (92 bytes,
// byte-identical to upstream wInd3x's decrypt.Payload for Nano3G).
var DecryptN3GPayload = mustDecode(
	"QOCf5T7/L+EE0E3iAACg4wAAjeUwAJ/lQBCg4wEgoOMAMKDjJOCf5T7/L+EE0I3iFACf5UAQoOMU" +
		"IJ/lMv8v4RDgn+Ue/y/hGAQAICCCAiIEHwAgQKoAINRIACA=")

// mustDecode returns the base64-decoded bytes or panics; used only for
// the two compile-time blobs whose lengths are asserted below.
func mustDecode(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic("device: malformed payload literal: " + err.Error())
	}
	return b
}

func init() {
	if len(HaxdfuN3GPayload) != 304 {
		panic("device: HaxdfuN3GPayload is not 304 bytes")
	}
	if len(DecryptN3GPayload) != 92 {
		panic("device: DecryptN3GPayload is not 92 bytes")
	}
}
