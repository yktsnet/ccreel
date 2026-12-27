// Package pathmap converts between home paths, which differ per device, and the device-independent form stored on the hub.
//
// On the hub, the leading home of a project name (-home-alice, -Users-alice) is stored as "~",
// and so is the leading home of "cwd" in jsonl (/home/alice, /Users/alice).
// The same session is the same bytes whichever device pushes it, so rsync can tell there is no difference.
package pathmap

import (
	"bytes"
	"strings"
)

const token = "~"

// EncodeDir replaces non-alphanumerics with "-", as Claude Code does when making project names.
func EncodeDir(path string) string {
	b := []byte(path)
	for i, c := range b {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9') {
			b[i] = '-'
		}
	}
	return string(b)
}

// Mapper converts relative to one device's home.
type Mapper struct {
	home    string // e.g. /home/alice
	homeDir string // e.g. -home-alice
	piHome  string // e.g. home-alice
}

func New(home string) Mapper {
	home = strings.TrimRight(home, "/")
	return Mapper{home: home, homeDir: EncodeDir(home), piHome: piDir(home)}
}

// ProjectToHub rewrites a project name under home to start with "~". Ones outside home are returned as is.
// A different directory that merely starts with the home's name, like -home-alice2-x, is not replaced.
func (m Mapper) ProjectToHub(name string) string {
	if name == m.homeDir {
		return token
	}
	if strings.HasPrefix(name, m.homeDir+"-") {
		return token + name[len(m.homeDir):]
	}
	return name
}

// ProjectFromHub is the inverse of ProjectToHub.
func (m Mapper) ProjectFromHub(name string) string {
	if name == token {
		return m.homeDir
	}
	if strings.HasPrefix(name, token+"-") {
		return m.homeDir + name[len(token):]
	}
	return name
}

// Pi names a project --<path>--, with only the separators replaced and the leading / dropped.
const piEdge = "--"

func piDir(path string) string {
	return strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimPrefix(path, "/"))
}

// PiProjectToHub is ProjectToHub for the project names of Pi (--home-alice-src-x-- → --~-src-x--).
func (m Mapper) PiProjectToHub(name string) string {
	return swapPiPrefix(name, m.piHome, token)
}

// PiProjectFromHub is the inverse of PiProjectToHub.
func (m Mapper) PiProjectFromHub(name string) string {
	return swapPiPrefix(name, token, m.piHome)
}

func swapPiPrefix(name, from, to string) string {
	rest, ok := strings.CutPrefix(name, piEdge+from)
	if !ok || !strings.HasPrefix(rest, "-") {
		return name
	}
	return piEdge + to + rest
}

var cwdKey = []byte(`"cwd":"`)

// ContentToHub rewrites "cwd" values in jsonl that start with home to start with "~".
// Paths other than cwd (tool input/output etc.) are not rewritten. resume needs only cwd.
func (m Mapper) ContentToHub(b []byte) []byte {
	return replaceCWDPrefix(b, m.home, token)
}

// ContentFromHub is the inverse of ContentToHub.
func (m Mapper) ContentFromHub(b []byte) []byte {
	return replaceCWDPrefix(b, token, m.home)
}

// replaceCWDPrefix replaces <from> with to in "cwd":"<from>" and "cwd":"<from>/...".
// Replaces only when <from> is followed by " or /, leaving other paths such as /home/alice2 alone.
func replaceCWDPrefix(b []byte, from, to string) []byte {
	if !bytes.Contains(b, cwdKey) {
		return b
	}
	pat := append(append([]byte{}, cwdKey...), from...)
	var out bytes.Buffer
	out.Grow(len(b))
	for {
		i := bytes.Index(b, pat)
		if i < 0 {
			out.Write(b)
			return out.Bytes()
		}
		end := i + len(pat)
		if end < len(b) && (b[end] == '"' || b[end] == '/') {
			out.Write(b[:i])
			out.Write(cwdKey)
			out.WriteString(to)
		} else {
			out.Write(b[:end])
		}
		b = b[end:]
	}
}
