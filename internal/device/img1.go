// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"encoding/binary"
	"fmt"
)

// IMG1 is the Apple Image1 wrapper. On the Classic (Nano3G family) the
// signed+encrypted and the format-2 plaintext ("unsigned") layouts
// differ only in the format byte and the signature / cert trailer.
// wheelhouse ships only the plaintext path here: it is what the patched
// ONB accepts after freeboot's install step.
const (
	IMG1HeaderSize = 0x800
	IMG1Magic      = "8702"
	IMG1FormatSigned = 2 // the wInd3x name — a plaintext body with no signature/cert
)

// IMG1Header captures the fields the plaintext-IMG1 writer sets. The
// rest of the 0x800-byte header is zeroes.
type IMG1Header struct {
	Entrypoint uint32
	BodyLength uint32 // same as DataLength / FooterCertOffset in the plaintext case
}

// ParseIMG1 reads magic + format + entrypoint + body length from an
// Apple Image1. Returns an error if the magic or format are unexpected.
func ParseIMG1(data []byte) (*IMG1Header, []byte, error) {
	if len(data) < IMG1HeaderSize {
		return nil, nil, fmt.Errorf("IMG1: short input (%d bytes)", len(data))
	}
	if string(data[0:4]) != IMG1Magic {
		return nil, nil, fmt.Errorf("IMG1: bad magic %q", string(data[0:4]))
	}
	entry := binary.LittleEndian.Uint32(data[8:12])
	bodyLen := binary.LittleEndian.Uint32(data[12:16])
	if int(bodyLen) > len(data)-IMG1HeaderSize {
		return nil, nil, fmt.Errorf("IMG1: body_length %#x exceeds payload %#x",
			bodyLen, len(data)-IMG1HeaderSize)
	}
	body := data[IMG1HeaderSize : IMG1HeaderSize+int(bodyLen)]
	return &IMG1Header{Entrypoint: entry, BodyLength: bodyLen}, body, nil
}

// MakeUnsignedIMG1N3G returns an unsigned (format-2, plaintext) IMG1 for
// a Nano3G/Classic: magic '8702', version '1.0', format 2, no
// signature/cert footer, body padded to 16 B and placed at offset 0x800.
// Mirrors wInd3x image.MakeUnsigned for Nano3G, byte-for-byte.
func MakeUnsignedIMG1N3G(entrypoint uint32, body []byte) []byte {
	if m := len(body) % 16; m != 0 {
		pad := make([]byte, 16-m)
		body = append(append([]byte(nil), body...), pad...)
	}
	header := make([]byte, 80)
	copy(header[0:4], IMG1Magic)
	copy(header[4:7], "1.0")
	header[7] = IMG1FormatSigned
	binary.LittleEndian.PutUint32(header[8:12], entrypoint)
	binary.LittleEndian.PutUint32(header[12:16], uint32(len(body))) // BodyLength
	binary.LittleEndian.PutUint32(header[16:20], uint32(len(body))) // DataLength
	binary.LittleEndian.PutUint32(header[20:24], uint32(len(body))) // FooterCertOffset
	binary.LittleEndian.PutUint32(header[24:28], 0)                 // FooterCertLength
	// The rest (header[28:80]) — Salt[32] + Unknown1[2] + SecurityEpoch[2] +
	// HeaderSignature[16] = 52 bytes — stays zero, as wInd3x's
	// MakeUnsigned leaves them for an unsigned Nano3G image.
	// Then zero-pad to 0x800 and append the body.
	out := make([]byte, IMG1HeaderSize+len(body))
	copy(out, header)
	copy(out[IMG1HeaderSize:], body)
	return out
}
