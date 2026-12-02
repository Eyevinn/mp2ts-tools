package ts

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

// dvbCharmaps are the ISO/IEC 8859 parts by their number (ETSI EN 300 468
// Tables A.3 and A.4). Part 11 and the parts that were never published are
// missing.
var dvbCharmaps = map[int]*charmap.Charmap{
	1: charmap.ISO8859_1, 2: charmap.ISO8859_2, 3: charmap.ISO8859_3, 4: charmap.ISO8859_4,
	5: charmap.ISO8859_5, 6: charmap.ISO8859_6, 7: charmap.ISO8859_7, 8: charmap.ISO8859_8,
	9: charmap.ISO8859_9, 10: charmap.ISO8859_10, 13: charmap.ISO8859_13, 14: charmap.ISO8859_14,
	15: charmap.ISO8859_15,
}

// latinDiacritics are the non-spacing marks 0xC1 to 0xCF of the default
// character table, as the combining characters that follow the letter in
// Unicode. In the table they come before it.
var latinDiacritics = [16]rune{
	0, 0x0300, 0x0301, 0x0302, 0x0303, 0x0304, 0x0306, 0x0307,
	0x0308, 0, 0x030a, 0x0327, 0, 0x030b, 0x0328, 0x030c,
}

// latinHigh are the characters 0xA0 to 0xFF of the default character table of
// ETSI EN 300 468 Figure A.1 (ISO/IEC 6937 with the euro sign), without the
// diacritics. 0 is a position that is not used.
var latinHigh = [96]rune{
	0x00a0, '¡', '¢', '£', '€', '¥', 0, '§', '¤', '‘', '“', '«', '←', '↑', '→', '↓',
	'°', '±', '²', '³', '×', 'µ', '¶', '·', '÷', '’', '”', '»', '¼', '½', '¾', '¿',
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	'―', '¹', '®', '©', '™', '♪', '¬', '¦', 0, 0, 0, 0, '⅛', '⅜', '⅝', '⅞',
	'Ω', 'Æ', 'Đ', 'ª', 'Ħ', 0, 'Ĳ', 'Ŀ', 'Ł', 'Ø', 'Œ', 'º', 'Þ', 'Ŧ', 'Ŋ', 'ŉ',
	'ĸ', 'æ', 'đ', 'ð', 'ħ', 'ı', 'ĳ', 'ŀ', 'ł', 'ø', 'œ', 'ß', 'þ', 'ŧ', 'ŋ', 0x00ad,
}

// DecodeText returns a DVB text field (ETSI EN 300 468 Annex A) as a string.
// The bytes before the text select its character table. Control codes are
// left out, but for the line break. A character that cannot be read becomes
// U+FFFD.
func DecodeText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	switch first := b[0]; {
	case first >= 0x20:
		return decodeLatin(b)
	case first == 0x10 && len(b) >= 3:
		if cm := dvbCharmaps[int(b[1])<<8|int(b[2])]; cm != nil {
			return decodeCharmap(b[3:], cm)
		}
	case first == 0x11:
		return decodeUTF16(b[1:])
	case first == 0x15:
		return dropControls(strings.ToValidUTF8(string(b[1:]), "�"))
	case first <= 0x0b:
		if cm := dvbCharmaps[int(first)+4]; cm != nil {
			return decodeCharmap(b[1:], cm)
		}
	}
	return strings.Repeat("�", 1)
}

// singleByteControl handles the control codes 0x80 to 0x9F of the one-byte
// tables: it reports one, and gives the line break for CR/LF.
func singleByteControl(c byte, sb *strings.Builder) bool {
	if c < 0x80 || c > 0x9f {
		return false
	}
	if c == 0x8a {
		sb.WriteByte('\n')
	}
	return true
}

func decodeLatin(b []byte) string {
	var sb strings.Builder
	var mark rune
	for _, c := range b {
		switch {
		case singleByteControl(c, &sb):
		case c >= 0xc1 && c <= 0xcf && latinDiacritics[c-0xc0] != 0:
			mark = latinDiacritics[c-0xc0]
			continue
		case c < 0xa0:
			sb.WriteRune(rune(c))
		case latinHigh[c-0xa0] != 0:
			sb.WriteRune(latinHigh[c-0xa0])
		default:
			sb.WriteRune(utf8.RuneError)
		}
		if mark != 0 {
			sb.WriteRune(mark)
			mark = 0
		}
	}
	return norm.NFC.String(sb.String())
}

func decodeCharmap(b []byte, cm *charmap.Charmap) string {
	var sb strings.Builder
	for _, c := range b {
		if !singleByteControl(c, &sb) {
			sb.WriteRune(cm.DecodeByte(c))
		}
	}
	return sb.String()
}

func decodeUTF16(b []byte) string {
	units := make([]uint16, 0, len(b)/2)
	for ; len(b) >= 2; b = b[2:] {
		units = append(units, uint16(b[0])<<8|uint16(b[1]))
	}
	return dropControls(string(utf16.Decode(units)))
}

// dropControls removes the control codes of the two-byte tables and of UTF-8
// text (U+E080 to U+E09F, and U+0080 to U+009F), keeping the line break.
func dropControls(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == 0xe08a || r == 0x8a:
			return '\n'
		case r >= 0xe080 && r <= 0xe09f, r >= 0x80 && r <= 0x9f:
			return -1
		}
		return r
	}, s)
}
