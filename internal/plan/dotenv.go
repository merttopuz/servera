package plan

import (
	"regexp"
	"strings"
)

// envLine is one KEY=value of a dotenv file, with what is written about it.
type envLine struct {
	Key, Value string
	// Comment is the text above it and after it.
	Comment string
	// optional says that whoever looked at the app knows it starts without it.
	optional bool
	// Off is a line behind a "#": the file shows it, and does not set it.
	Off bool
	// double says that the value stood in double quotes, in which \n is a new line.
	double bool
}

var (
	envKey  = regexp.MustCompile(`^(?:export\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*(?:=|:\s)\s*(.*)$`)
	envOff  = regexp.MustCompile(`^#+\s?((?:export\s+)?[A-Z][A-Z0-9_]*\s*=.*)$`)
	ruler   = regexp.MustCompile(`^[\s#=*~_+-]*$`)
	valueIn = regexp.MustCompile(`^(?:"((?:[^"\\]|\\.)*)"|'([^']*)'|` + "`([^`]*)`" + `)\s*(?:#\s*(.*))?$`)
)

// parseEnv reads a dotenv file. A comment belongs to the line right below it, and to those after it
// that begin with the same word: "# from the Stripe dashboard" is for every STRIPE_ line under it.
func parseEnv(content string) []envLine {
	var out []envLine
	var above []string
	fresh, about := true, "" // nothing was set since the comment began; the word its first line begins with
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(content, "\xef\xbb\xbf"), "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		off := false
		if m := envOff.FindStringSubmatch(line); m != nil {
			line, off = strings.TrimSpace(m[1]), true
		}
		switch {
		case line == "":
			above, fresh = nil, true
			continue
		case strings.HasPrefix(line, "#"):
			if !fresh {
				above, fresh = nil, true
			}
			if text := strings.TrimSpace(strings.TrimLeft(line, "# ")); !ruler.MatchString(text) {
				above = append(above, text)
			}
			continue
		}
		m := envKey.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		text := m[2]
		if more := goesOn(text, lines[i+1:]); more > 0 && !off {
			text += "\n" + strings.Join(lines[i+1:i+1+more], "\n")
			i += more
		}
		value, after := envValue(text)
		word, _, _ := strings.Cut(m[1], "_")
		if fresh {
			about = word
		} else if word != about {
			above = nil
		}
		comment := strings.Join(above, " ")
		if after != "" {
			comment = strings.TrimSpace(after + " " + comment)
		}
		fresh = false
		out = append(out, envLine{Key: m[1], Value: value, Comment: comment, Off: off, double: strings.HasPrefix(text, `"`)})
	}
	return out
}

// goesOn is how many of the lines below still belong to a value: one that begins with a quote ends
// with the next one, and a private key is written over many lines.
func goesOn(text string, below []string) int {
	if text == "" || !strings.ContainsRune("\"'`", rune(text[0])) || closes(text[1:], text[0]) {
		return 0
	}
	for i, l := range below {
		if closes(l, text[0]) {
			return i + 1
		}
	}
	return 0
}

func closes(s string, quote byte) bool {
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && quote == '"':
			i++
		case s[i] == quote:
			return true
		}
	}
	return false
}

// envValue separates a value from the comment behind it.
func envValue(s string) (value, comment string) {
	s = strings.TrimSpace(s)
	if m := valueIn.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1] + m[2] + m[3]), m[4]
	}
	if strings.HasPrefix(s, "#") {
		return "", strings.TrimSpace(s[1:])
	}
	if i := strings.Index(s, " #"); i >= 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+2:])
	}
	return s, ""
}

var (
	localURL = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://(?:[^/@\s]*@)?(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]|host\.docker\.internal)(?::\d+)?(?:[/?#]\S*)?$`)
	webLocal = regexp.MustCompile(`(?i)^https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0)(?::\d+)?(?:/[\w./-]*)?$`)
	// nearby is a name without a dot, as a Compose file gives one, or an address of the same house.
	nearby    = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://(?:[^/@\s]*@)?(?:[a-z0-9_-]+|10\.[\d.]+|192\.168\.[\d.]+)(?::\d+)?(?:[/?#]\S*)?$`)
	scheme    = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*)://`)
	plainWord = regexp.MustCompile(`(?i)^(?:true|false|yes|no|on|off|[01]|development|production|staging|test|local|debug|info|warn(?:ing)?|error)$`)
	portKey   = regexp.MustCompile(`(?:^|_)PORT$`)
	portOnly  = regexp.MustCompile(`^\d{2,5}$`)
)

// EnvValues are the values a dotenv file sets. They stay on the person's computer until Deploy, so
// this is for a client that packs the folder; the planner itself never sees them.
func EnvValues(content string) map[string]string {
	out := map[string]string{}
	for _, l := range parseEnv(content) {
		if l.Off {
			continue
		}
		v := l.Value
		if l.double {
			v = strings.TrimSpace(escaped.ReplaceAllStringFunc(v, func(e string) string {
				switch e[1] {
				case 'n':
					return "\n"
				case 'r':
					return "\r"
				case 't':
					return "\t"
				case '"', '\\', '$', '`':
					return e[1:]
				}
				return e
			}))
		}
		out[l.Key] = v
	}
	return out
}

var escaped = regexp.MustCompile(`(?s)\\.`)

var (
	noPath  = regexp.MustCompile(`[;=\x00-\x1f\x7f]`)
	oneWord = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)
)

// sqliteFile is the path of a database file, without what is written behind it: a file: address may
// carry a token there. Empty for what is no path, as a list of settings that ends like one is not.
func sqliteFile(v string) string {
	v, _, _ = strings.Cut(v, "?")
	if noPath.MatchString(v) {
		return ""
	}
	rest := v
	if s := scheme.FindString(v); strings.HasPrefix(strings.ToLower(s), "sqlite") || strings.EqualFold(s, "file://") {
		rest = v[len(s):]
	}
	if !sqlitePath.MatchString(v) || strings.Contains(rest, "://") || strings.ContainsAny(rest, "@") {
		return ""
	}
	return v
}

// keptMark stands for a value that stayed where it was.
const keptMark = "[kept]"

// NamesOnly is what may be known of a dotenv file that holds values: the names in it, and of the
// values only what cannot be a secret and decides the plan: a switch, a port, an address of this
// computer, the path of a database file, what kind of database an address is for. It is what a client sends in place of the file, and all the server
// keeps of one that was sent whole.
func NamesOnly(content string) string {
	var b strings.Builder
	for _, l := range parseEnv(content) {
		if l.Off {
			continue
		}
		v := l.Value
		switch {
		case v == "" || v == keptMark || databaseWhich.MatchString(l.Key) && oneWord.MatchString(v) && kindOfWord(v) != "":
		case localHosts.MatchString(v) && !strings.Contains(v, ","):
		case plainWord.MatchString(v) && !hides(l.Key), webLocal.MatchString(v):
		case portKey.MatchString(l.Key) && portOnly.MatchString(v):
		case sqliteFile(v) != "":
			v = sqliteFile(v)
		case scheme.MatchString(v) && !strings.HasPrefix(strings.ToLower(v), "http"):
			at := ""
			if localURL.MatchString(v) || nearby.MatchString(v) {
				at = "localhost"
			}
			v = scheme.FindString(v) + at
		default:
			v = keptMark
		}
		b.WriteString(l.Key + "=" + v + "\n")
	}
	return b.String()
}
