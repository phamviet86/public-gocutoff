package notes

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Marker lines around the generated block. A marker counts only when it is
// alone on its line, so prose may mention it.
const (
	Begin = "<!-- gocutoff:begin -->"
	End   = "<!-- gocutoff:end -->"

	settingsPrefix = "<!-- gocutoff:settings "
)

// Settings are the inputs a block was generated with. They are stored in the
// block so that later runs need no flags and no model lookup.
type Settings struct {
	Cutoff     string // YYYY-MM-DD, resolved
	Model      string // optional, informational
	MarginDays int
	MaxTokens  int
}

func (s Settings) line() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%scutoff=%s", settingsPrefix, s.Cutoff)
	if s.Model != "" {
		fmt.Fprintf(&b, " model=%s", s.Model)
	}
	fmt.Fprintf(&b, " margin-days=%d max-tokens=%d -->", s.MarginDays, s.MaxTokens)
	return b.String()
}

// ParseSettings reads the settings line of a block.
func ParseSettings(block string) (Settings, bool) {
	for _, line := range strings.Split(block, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), settingsPrefix)
		if !ok {
			continue
		}
		var s Settings
		var err1, err2 error
		for _, f := range strings.Fields(strings.TrimSuffix(rest, "-->")) {
			k, v, _ := strings.Cut(f, "=")
			switch k {
			case "cutoff":
				s.Cutoff = v
			case "model":
				s.Model = v
			case "margin-days":
				s.MarginDays, err1 = strconv.Atoi(v)
			case "max-tokens":
				s.MaxTokens, err2 = strconv.Atoi(v)
			}
		}
		return s, s.Cutoff != "" && err1 == nil && err2 == nil
	}
	return Settings{}, false
}

// Doc is a file split around its gocutoff block.
type Doc struct {
	before, block, after []byte
	found                bool
}

// Split locates the block in data. It fails if the markers are not exactly
// one begin line followed by one end line.
func Split(data []byte) (*Doc, error) {
	begin, begins, end, ends := -1, 0, -1, 0
	for pos := 0; pos < len(data); {
		stop := len(data)
		if i := bytes.IndexByte(data[pos:], '\n'); i >= 0 {
			stop = pos + i
		}
		switch string(bytes.TrimSpace(data[pos:stop])) {
		case Begin:
			begins++
			begin = pos
		case End:
			ends++
			end = len(bytes.TrimSuffix(data[:stop], []byte("\r")))
		}
		pos = stop + 1
	}
	switch {
	case begins == 0 && ends == 0:
		return &Doc{before: data}, nil
	case begins > 1 || ends > 1:
		return nil, fmt.Errorf("found %d begin and %d end markers, want one of each; remove the extra gocutoff blocks", begins, ends)
	case begins == 0:
		return nil, errors.New("found an end marker without a begin marker; restore " + Begin + " or delete the block")
	case ends == 0:
		return nil, errors.New("found a begin marker without an end marker; restore " + End + " or delete the block")
	case end < begin:
		return nil, errors.New("the end marker comes before the begin marker")
	}
	return &Doc{before: data[:begin], block: data[begin:end], after: data[end:], found: true}, nil
}

// Block returns the current block with LF line endings.
func (d *Doc) Block() (string, bool) {
	return strings.ReplaceAll(string(d.block), "\r\n", "\n"), d.found
}

// With returns the file with block in place of the current one, or appended
// after a blank line. All other bytes are kept. Files with CRLF line endings
// get a CRLF block.
func (d *Doc) With(block string) []byte {
	nl := "\n"
	if bytes.Contains(d.before, []byte("\r\n")) || bytes.Contains(d.after, []byte("\r\n")) || bytes.Contains(d.block, []byte("\r\n")) {
		nl = "\r\n"
		block = strings.ReplaceAll(block, "\n", nl)
	}
	var out bytes.Buffer
	out.Write(d.before)
	if !d.found && len(d.before) > 0 {
		if !bytes.HasSuffix(d.before, []byte("\n")) {
			out.WriteString(nl)
		}
		out.WriteString(nl)
	}
	out.WriteString(block)
	if d.found {
		out.Write(d.after)
	} else {
		out.WriteString(nl)
	}
	return out.Bytes()
}
