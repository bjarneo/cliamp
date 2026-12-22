package tomlutil

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// CheckFields checks each line before a store rewrites a document. The
// permissive reader can still show the valid sections of a damaged file. Each
// section needs one of the given names and the field required. Each value must
// end on its line, because an open string or array takes the sections below it.
// check gets the header of the section and each other field. Values keep their
// quotes.
func CheckFields(data []byte, sections []string, required string, check func(section, key, value string) bool) error {
	var section string
	complete := true
	seen := make(map[string]bool)
	var lines lineScanner
	n := 0
	for raw := range strings.SplitSeq(trimUTF8BOM(data), "\n") {
		n++
		line := stripComment(strings.TrimSpace(raw))
		if line == "" {
			continue
		}
		lines.next(line)
		if strings.HasPrefix(line, "[") {
			section = headerKey(line)
			known := slices.ContainsFunc(sections, func(name string) bool { return section == "[["+name+"]]" })
			if !complete || !known {
				return fmt.Errorf("line %d: invalid section or incomplete previous section", n)
			}
			complete = false
			clear(seen)
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		switch {
		case !ok || key == "" || section == "" || seen[key] || lines.open():
			ok = false
		case key == required:
			complete = ValidString(val) && Unquote(val) != ""
			ok = complete
		default:
			ok = check(section, key, val)
		}
		if !ok {
			return fmt.Errorf("line %d: invalid, duplicate or unsupported field %q", n, key)
		}
		seen[key] = true
	}
	if !complete {
		return fmt.Errorf("the last section has no %s", required)
	}
	return nil
}

// CheckEntries is CheckFields for a store with 1 kind of section. It accepts
// each key, because a later version can add one.
func CheckEntries(data []byte, section, required string) error {
	return CheckFields(data, []string{section}, required, func(_, _, value string) bool {
		quoted := strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'")
		return value != "" && (!quoted || ValidString(value))
	})
}

// ValidString reports whether value is a complete string on one line, with its
// quotes.
func ValidString(value string) bool {
	if len(value) < 2 {
		return false
	}
	if value[0] == '\'' {
		return value[len(value)-1] == '\'' && !strings.Contains(value[1:len(value)-1], "'")
	}
	_, err := strconv.Unquote(value)
	return value[0] == '"' && err == nil
}

// ParseSections parses a minimal TOML document made up of repeated
// [[<section>]] blocks of `key = "value"` lines. For each section header it
// calls emit once with the accumulated fields, with values unquoted via
// Unquote. Blank lines, comments (#), and lines outside any section are
// ignored. An empty section still triggers emit, so callers apply their own
// validation. When a key repeats within a section, the last value wins.
func ParseSections(data []byte, section string, emit func(fields map[string]string)) {
	ParseNamedSections(data, []string{section}, func(_ string, fields map[string]string) {
		emit(fields)
	})
}

// ParseNamedSections is like ParseSections but accepts several section names
// and passes the matched section name to emit. Sections may be interleaved;
// emit follows document order.
func ParseNamedSections(data []byte, sections []string, emit func(section string, fields map[string]string)) {
	headers := make(map[string]string, len(sections))
	for _, s := range sections {
		headers["[["+s+"]]"] = s
	}
	var fields map[string]string
	cur := ""
	flush := func() {
		if fields != nil {
			emit(cur, fields)
		}
	}
	var lines lineScanner
	for rawLine := range strings.SplitSeq(trimUTF8BOM(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if !lines.next(line) || line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			flush()
			fields = nil
			cur = ""
			if name, ok := headers[headerKey(tableHeader(line))]; ok {
				fields = make(map[string]string)
				cur = name
			}
			// An unrecognized or malformed header still ends the section we
			// were in, so its fields cannot leak into the previous section.
			continue
		}
		if fields == nil {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		fields[strings.TrimSpace(key)] = Unquote(stripComment(strings.TrimSpace(val)))
	}
	flush()
}

// UnknownHeaders returns the table headers in data that ParseNamedSections
// would skip for the given section names, in document order: other names such
// as [[stations]] or [station], and malformed ones such as [[station. Callers
// use it to warn about sections that are ignored.
func UnknownHeaders(data []byte, sections ...string) []string {
	known := make(map[string]bool, len(sections))
	for _, s := range sections {
		known["[["+s+"]]"] = true
	}
	var unknown []string
	var lines lineScanner
	for rawLine := range strings.SplitSeq(trimUTF8BOM(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if !lines.next(line) || !strings.HasPrefix(line, "[") {
			continue
		}
		if header := tableHeader(line); !known[headerKey(header)] {
			unknown = append(unknown, header)
		}
	}
	return unknown
}

// trimUTF8BOM strips a leading UTF-8 byte order mark so files saved by editors
// or shells that emit a BOM (common on Windows) still parse their first header.
func trimUTF8BOM(data []byte) string {
	return strings.TrimPrefix(string(data), "\uFEFF")
}

// tableHeader returns a header line such as [[station]] # note without its
// trailing comment. A # inside a quoted key is part of the key.
func tableHeader(line string) string {
	return stripComment(line)
}

// stripComment returns s without an unquoted trailing # comment.
func stripComment(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote == '"' && c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// headerKey returns an array-table header in the [[name]] form, so that
// [[ name ]], [["name"]] and [['name']] match it too. Other headers are
// returned unchanged.
func headerKey(header string) string {
	if !strings.HasPrefix(header, "[[") || !strings.HasSuffix(header, "]]") {
		return header
	}
	key := Unquote(strings.TrimSpace(header[2 : len(header)-2]))
	return "[[" + key + "]]"
}

// lineScanner tracks multi-line strings and arrays, so that a line inside one,
// such as ["Jazz"] in an array or [Live] in a string, is not read as a header.
type lineScanner struct {
	closer string // closing delimiter of an open multi-line string
	depth  int    // brackets still open in a multi-line array
}

// open reports whether a multi-line value continues on the next line.
func (s *lineScanner) open() bool {
	return s.closer != "" || s.depth > 0
}

// next reports whether line starts outside any multi-line value, then
// consumes it. line must already be trimmed.
func (s *lineScanner) next(line string) bool {
	outside := !s.open()
	if outside && strings.HasPrefix(line, "[") {
		// A header line; its brackets open no array.
		return true
	}
	for i := 0; i < len(line); i++ {
		if s.closer != "" {
			// In a """ string a backslash escapes the next character, so
			// \""" is a quote followed by "" and does not close it.
			for ; i < len(line) && !strings.HasPrefix(line[i:], s.closer); i++ {
				if s.closer == `"""` && line[i] == '\\' {
					i++
				}
			}
			if i >= len(line) {
				return outside
			}
			// Consume 4-quote and 5-quote endings so the final 3 quotes close
			// the multiline string without opening a phantom single-line quote.
			q := s.closer[0]
			run := len(s.closer)
			for run < 5 && i+run < len(line) && line[i+run] == q {
				run++
			}
			i += run - 1
			s.closer = ""
			continue
		}
		switch c := line[i]; c {
		case '#':
			return outside
		case '[':
			s.depth++
		case ']':
			if s.depth > 0 {
				s.depth--
			}
		case '"', '\'':
			if strings.HasPrefix(line[i:], strings.Repeat(string(c), 3)) {
				s.closer = strings.Repeat(string(c), 3)
				i += 2
				continue
			}
			// A single-line string: skip to its closing quote.
			for i++; i < len(line) && line[i] != c; i++ {
				if c == '"' && line[i] == '\\' {
					i++
				}
			}
		}
	}
	return outside
}
