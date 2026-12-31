// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"strings"
)

// Bare is a picture without what else its file says: where it was taken and
// with what, who made it, its first name, the words somebody gave a model for
// it. The picture itself is not touched, except that one stored on its side is
// turned (Plain), because what said so is gone.
//
// made is the source type its record gives it. One a model made says so, and
// nothing more: that is for whoever sees it, and the rest is the owner's.
func Bare(format string, body []byte, made string) ([]byte, error) {
	broken := errors.New("is not a whole picture")
	switch format {
	case "jpeg":
		if orientationOf(format, body).Transforms() {
			d, err := Plain(format, body, 1<<14)
			if err != nil {
				return nil, err
			}
			body = d.Body
		}
		return bareJPEG(body, sayMade(made))
	case "png":
		return barePNG(body, sayMade(made))
	case "gif":
		return bareGIF(body)
	case "webp", "avif":
		d, err := Plain(format, body, 0)
		return d.Body, err
	}
	return nil, broken
}

// sayMade is the picture's one remark, for the source types that have one.
func sayMade(source string) string {
	if source = source[strings.LastIndexByte(source, '/')+1:]; !strings.Contains(strings.ToLower(source), "algorithmicmedia") ||
		strings.Trim(source, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return ""
	}
	return `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description rdf:about="" xmlns:Iptc4xmpExt="http://iptc.org/std/Iptc4xmpExt/2008-02-29/" ` +
		`Iptc4xmpExt:DigitalSourceType="http://cv.iptc.org/newscodes/digitalsourcetype/` + source + `"/></rdf:RDF></x:xmpmeta>`
}

// bareJPEG keeps the parts a picture is drawn from: every table and scan, how
// its colours are meant (JFIF, a colour profile, Adobe's one word on it).
func bareJPEG(body []byte, say string) ([]byte, error) {
	broken := errors.New("is not a whole JPEG file")
	if len(body) < 4 || body[0] != 0xFF || body[1] != 0xD8 {
		return nil, broken
	}
	out := []byte{0xFF, 0xD8}
	said := func() {
		if say != "" {
			head := "http://ns.adobe.com/xap/1.0/\x00" + say
			out = append(out, 0xFF, 0xE1)
			out = binary.BigEndian.AppendUint16(out, uint16(len(head)+2))
			out = append(out, head...)
			say = ""
		}
	}
	for at := 2; ; {
		for at < len(body) && body[at] == 0xFF && at+1 < len(body) && body[at+1] == 0xFF {
			at++ // filling
		}
		if at+4 > len(body) || body[at] != 0xFF {
			return nil, broken
		}
		mark, n := body[at+1], int(binary.BigEndian.Uint16(body[at+2:at+4]))
		end := at + 2 + n
		if n < 2 || end > len(body) {
			return nil, broken
		}
		part := body[at+4 : end]
		switch {
		case mark == 0xE0 && strings.HasPrefix(string(part), "JFIF\x00") && len(part) >= 14:
			// Without the small picture it may carry, which can be the one
			// from before the person cut something away.
			out = append(out, 0xFF, 0xE0, 0, 16)
			out = append(append(out, part[:12]...), 0, 0)
		case mark == 0xE2 && strings.HasPrefix(string(part), "ICC_PROFILE\x00"), mark == 0xEE && strings.HasPrefix(string(part), "Adobe"):
			out = append(out, body[at:end]...)
		case mark >= 0xE0 && mark <= 0xEF, mark == 0xFE:
		default:
			said()
			out = append(out, body[at:end]...)
		}
		at = end
		if mark != 0xDA {
			continue
		}
		// The picture itself, up to the next mark that is one.
		for at+1 < len(body) && (body[at] != 0xFF || body[at+1] == 0 || body[at+1] >= 0xD0 && body[at+1] <= 0xD7) {
			at++
		}
		out = append(out, body[end:min(at, len(body))]...)
		if at+1 >= len(body) || body[at+1] == 0xD9 {
			// What follows its end, another picture or a film, does not come.
			return append(out, 0xFF, 0xD9), nil
		}
	}
}

// pngParts are the parts of a PNG file that are the picture and its colours.
var pngParts = map[string]bool{"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true, "tRNS": true, "gAMA": true, "cHRM": true,
	"sRGB": true, "iCCP": true, "sBIT": true, "cICP": true, "mDCV": true, "cLLI": true, "pHYs": true, "bKGD": true,
	"acTL": true, "fcTL": true, "fdAT": true}

func barePNG(body []byte, say string) ([]byte, error) {
	broken := errors.New("is not a whole PNG file")
	if len(body) < 8 || string(body[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, broken
	}
	out := append([]byte(nil), body[:8]...)
	for at := 8; at+12 <= len(body); {
		n := int(binary.BigEndian.Uint32(body[at : at+4]))
		end := at + 12 + n
		if n < 0 || end < at || end > len(body) {
			return nil, broken
		}
		name := string(body[at+4 : at+8])
		if name == "IDAT" && say != "" {
			chunk := []byte("iTXtXML:com.adobe.xmp\x00\x00\x00\x00\x00" + say)
			out = binary.BigEndian.AppendUint32(out, uint32(len(chunk)-4))
			out = append(out, chunk...)
			out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(chunk))
			say = ""
		}
		if pngParts[name] {
			out = append(out, body[at:end]...)
		}
		if name == "IEND" {
			return out, nil
		}
		at = end
	}
	return nil, broken
}

// bareGIF leaves out remarks and every program's own notes but the one that
// says how often a moving picture starts again.
func bareGIF(body []byte) ([]byte, error) {
	broken := errors.New("is not a whole GIF file")
	if len(body) < 13 || string(body[:4]) != "GIF8" {
		return nil, broken
	}
	at := 13
	if body[10]&0x80 != 0 {
		at += 3 << (body[10]&7 + 1)
	}
	if at > len(body) {
		return nil, broken
	}
	out := append([]byte(nil), body[:at]...)
	blocks := func(i int) int { // to the end of a run of small blocks
		for i < len(body) && body[i] != 0 {
			i += 1 + int(body[i])
		}
		return i + 1
	}
	for at < len(body) {
		from := at
		switch body[at] {
		case 0x3B:
			return append(out, 0x3B), nil
		case 0x21:
			if at+3 > len(body) {
				return nil, broken
			}
			at = blocks(at + 2)
			keep := body[from+1] == 0xF9 || body[from+1] == 0xFF && at > from+14 && at <= len(body) &&
				(string(body[from+3:from+14]) == "NETSCAPE2.0" || string(body[from+3:from+14]) == "ANIMEXTS1.0")
			if at > len(body) {
				return nil, broken
			}
			if keep {
				out = append(out, body[from:at]...)
			}
		case 0x2C:
			if at+11 > len(body) {
				return nil, broken
			}
			i := at + 10
			if body[at+9]&0x80 != 0 {
				i += 3 << (body[at+9]&7 + 1)
			}
			if at = blocks(i + 1); at > len(body) {
				return nil, broken
			}
			out = append(out, body[from:at]...)
		default:
			return nil, broken
		}
	}
	return nil, broken
}
