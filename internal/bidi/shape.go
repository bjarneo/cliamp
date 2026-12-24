package bidi

import "golang.org/x/text/unicode/bidi"

// joining is the Joining_Type of an Arabic character, from the Unicode data
// file ArabicShaping.txt.
type joining uint8

const (
	joinNone        joining = iota // joins neither neighbor
	joinRight                      // joins only the letter before it
	joinDual                       // joins both neighbors
	joinCausing                    // tatweel and ZWJ: makes both neighbors join
	joinTransparent                // a mark: its neighbors join across it
)

// rightJoining and dualJoining are the inclusive ranges of the Arabic letters.
// They include the letters that have no presentation form, because such a letter
// still sets the form of its neighbors.
var rightJoining = [][2]rune{
	{0x0622, 0x0625}, {0x0627, 0x0627}, {0x0629, 0x0629}, {0x062F, 0x0632}, {0x0648, 0x0648},
	{0x0671, 0x0673}, {0x0675, 0x0677}, {0x0688, 0x0699}, {0x06C0, 0x06C0}, {0x06C3, 0x06CB},
	{0x06CD, 0x06CD}, {0x06CF, 0x06CF}, {0x06D2, 0x06D3}, {0x06D5, 0x06D5}, {0x06EE, 0x06EF},
	{0x0759, 0x075B}, {0x076B, 0x076C}, {0x0771, 0x0771}, {0x0773, 0x0774}, {0x0778, 0x0779},
	{0x0870, 0x0882}, {0x088E, 0x088E}, {0x08AA, 0x08AC}, {0x08AE, 0x08AE}, {0x08B1, 0x08B2},
	{0x08B9, 0x08B9},
}

var dualJoining = [][2]rune{
	{0x0620, 0x0620}, {0x0626, 0x0626}, {0x0628, 0x0628}, {0x062A, 0x062E}, {0x0633, 0x063F},
	{0x0641, 0x0647}, {0x0649, 0x064A}, {0x066E, 0x066F}, {0x0678, 0x0687}, {0x069A, 0x06BF},
	{0x06C1, 0x06C2}, {0x06CC, 0x06CC}, {0x06CE, 0x06CE}, {0x06D0, 0x06D1}, {0x06FA, 0x06FC},
	{0x06FF, 0x06FF}, {0x0750, 0x0758}, {0x075C, 0x076A}, {0x076D, 0x0770}, {0x0772, 0x0772},
	{0x0775, 0x0777}, {0x077A, 0x077F}, {0x0886, 0x0886}, {0x0889, 0x088D}, {0x088F, 0x088F},
	{0x08A0, 0x08A9}, {0x08AF, 0x08B0}, {0x08B3, 0x08B8}, {0x08BA, 0x08C8},
}

// letterForms names the presentation forms of a letter. They run isolated,
// final, initial, medial from start, and count tells how many the letter has.
type letterForms struct {
	start rune
	count uint8
}

var presentationForms = map[rune]letterForms{
	0x0621: {0xFE80, 1}, 0x0622: {0xFE81, 2}, 0x0623: {0xFE83, 2}, 0x0624: {0xFE85, 2},
	0x0625: {0xFE87, 2}, 0x0626: {0xFE89, 4}, 0x0627: {0xFE8D, 2}, 0x0628: {0xFE8F, 4},
	0x0629: {0xFE93, 2}, 0x062A: {0xFE95, 4}, 0x062B: {0xFE99, 4}, 0x062C: {0xFE9D, 4},
	0x062D: {0xFEA1, 4}, 0x062E: {0xFEA5, 4}, 0x062F: {0xFEA9, 2}, 0x0630: {0xFEAB, 2},
	0x0631: {0xFEAD, 2}, 0x0632: {0xFEAF, 2}, 0x0633: {0xFEB1, 4}, 0x0634: {0xFEB5, 4},
	0x0635: {0xFEB9, 4}, 0x0636: {0xFEBD, 4}, 0x0637: {0xFEC1, 4}, 0x0638: {0xFEC5, 4},
	0x0639: {0xFEC9, 4}, 0x063A: {0xFECD, 4}, 0x0641: {0xFED1, 4}, 0x0642: {0xFED5, 4},
	0x0643: {0xFED9, 4}, 0x0644: {0xFEDD, 4}, 0x0645: {0xFEE1, 4}, 0x0646: {0xFEE5, 4},
	0x0647: {0xFEE9, 4}, 0x0648: {0xFEED, 2}, 0x0649: {0xFEEF, 2}, 0x064A: {0xFEF1, 4},
	0x0671: {0xFB50, 2}, 0x0677: {0xFBDD, 1}, 0x0679: {0xFB66, 4}, 0x067A: {0xFB5E, 4},
	0x067B: {0xFB52, 4}, 0x067E: {0xFB56, 4}, 0x067F: {0xFB62, 4}, 0x0680: {0xFB5A, 4},
	0x0683: {0xFB76, 4}, 0x0684: {0xFB72, 4}, 0x0686: {0xFB7A, 4}, 0x0687: {0xFB7E, 4},
	0x0688: {0xFB88, 2}, 0x068C: {0xFB84, 2}, 0x068D: {0xFB82, 2}, 0x068E: {0xFB86, 2},
	0x0691: {0xFB8C, 2}, 0x0698: {0xFB8A, 2}, 0x06A4: {0xFB6A, 4}, 0x06A6: {0xFB6E, 4},
	0x06A9: {0xFB8E, 4}, 0x06AD: {0xFBD3, 4}, 0x06AF: {0xFB92, 4}, 0x06B1: {0xFB9A, 4},
	0x06B3: {0xFB96, 4}, 0x06BA: {0xFB9E, 2}, 0x06BB: {0xFBA0, 4}, 0x06BE: {0xFBAA, 4},
	0x06C0: {0xFBA4, 2}, 0x06C1: {0xFBA6, 4}, 0x06C5: {0xFBE0, 2}, 0x06C6: {0xFBD9, 2},
	0x06C7: {0xFBD7, 2}, 0x06C8: {0xFBDB, 2}, 0x06C9: {0xFBE2, 2}, 0x06CB: {0xFBDE, 2},
	0x06CC: {0xFBFC, 4}, 0x06D0: {0xFBE4, 4}, 0x06D2: {0xFBAE, 2}, 0x06D3: {0xFBB0, 2},
}

// Alef maksura is the only letter whose initial and medial forms are not next
// to its other two.
const (
	alefMaksura        = '\u0649'
	alefMaksuraInitial = '\uFBE8'
	alefMaksuraMedial  = '\uFBE9'
)

const (
	lam     = '\u0644'
	tatweel = '\u0640'
	zwnj    = '\u200C'
	zwj     = '\u200D'
)

// lamAlef returns the isolated ligature of lam and the given alef. The final
// ligature is the code after it.
func lamAlef(alef rune) (rune, bool) {
	switch alef {
	case '\u0622':
		return '\uFEF5', true
	case '\u0623':
		return '\uFEF7', true
	case '\u0625':
		return '\uFEF9', true
	case '\u0627':
		return '\uFEFB', true
	}
	return 0, false
}

func inRanges(ranges [][2]rune, r rune) bool {
	lo, hi := 0, len(ranges)
	for lo < hi {
		mid := (lo + hi) / 2
		switch {
		case r < ranges[mid][0]:
			hi = mid
		case r > ranges[mid][1]:
			lo = mid + 1
		default:
			return true
		}
	}
	return false
}

func joiningOf(c char) joining {
	switch {
	case c.r == zwj || c.r == tatweel || c.r >= 0x0883 && c.r <= 0x0885:
		return joinCausing
	case c.r == zwnj:
		return joinNone
	case c.class == bidi.NSM || c.class == bidi.BN || isDirectionMark(c.r):
		return joinTransparent
	case inRanges(rightJoining, c.r):
		return joinRight
	case inRanges(dualJoining, c.r):
		return joinDual
	}
	return joinNone
}

// shape replaces the Arabic letters of text, which is in logical order, with
// the presentation forms that their neighbors call for. It returns the shorter
// text when a lam and an alef become one ligature.
func shape(text []char) []char {
	joins := make([]joining, len(text))
	for i, c := range text {
		joins[i] = joiningOf(c)
	}
	// neighbor returns the first character that is not a mark from i in the
	// direction step, or -1.
	neighbor := func(i, step int) int {
		for i += step; i >= 0 && i < len(text); i += step {
			if joins[i] != joinTransparent {
				return i
			}
		}
		return -1
	}
	drop := make([]bool, len(text))
	for i, c := range text {
		if drop[i] || joins[i] != joinRight && joins[i] != joinDual && c.r != '\u0621' {
			continue
		}
		prev, next := neighbor(i, -1), neighbor(i, 1)
		before := prev >= 0 && (joins[prev] == joinDual || joins[prev] == joinCausing) && joins[i] != joinNone
		after := joins[i] == joinDual && next >= 0 && joins[next] != joinNone
		if c.r == lam && next >= 0 {
			if ligature, ok := lamAlef(text[next].r); ok {
				if before {
					ligature++
				}
				text[i].r = ligature
				text[i].underline = c.underline || text[next].underline
				drop[next] = true
				continue
			}
		}
		text[i].r = letterForm(c.r, before, after)
	}
	kept := text[:0]
	for i, c := range text {
		if !drop[i] {
			kept = append(kept, c)
		}
	}
	return kept
}

// letterForm returns the form of r that joins the letter before it, the letter
// after it, or both. It returns r when the font has no code for that form.
func letterForm(r rune, before, after bool) rune {
	if r == alefMaksura && after {
		if before {
			return alefMaksuraMedial
		}
		return alefMaksuraInitial
	}
	forms, ok := presentationForms[r]
	if !ok {
		return r
	}
	offset := uint8(0)
	if before {
		offset++
	}
	if after {
		offset += 2
	}
	if offset >= forms.count {
		return r
	}
	return forms.start + rune(offset)
}
