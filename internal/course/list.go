package course

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2"
)

// The list of courses on huettner.io (Gesamtbild: "kurze Namen auf
// huettner.io"; step 5, part 5c): a course's short name, so that a student
// installs it by its name (kingo install abp-fmba-2027), with its title,
// the address of its file, and its teacher's key. kingo takes a listed
// course only with that key, also from its address (Frank, 3 Dec 2026:
// "Liste nennt den Schlüssel"): the list, not the first file, says whose
// course it is.

// ListAddress is where the list is.
const ListAddress = "https://huettner.io/kingo/courses.toml"

// ListFormat is the newest format of the list this kingo reads.
const ListFormat = 1

// Listed is a course in the list.
type Listed struct {
	Name    string `toml:"-"` // its name, the key of its table
	Title   string `toml:"title"`
	Address string `toml:"address"` // of its file: https://…/abp-fmba-2027.kingo
	Key     string `toml:"key"`     // its teacher's public key, in base64, as kingo keeps it
}

// CheckAddress checks the address of a course file: https only, and
// without a name before an @ (https://uni.edu@evil.com/ goes to evil.com);
// with local, also http on this laptop (127.0.0.1 with a port), for the
// tests (plan of step 3, "Adressen"). It returns the address as kingo uses
// it.
func CheckAddress(s string, local bool) (string, error) {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Host == "" || u.Opaque != "" || strings.ContainsFunc(s, unicode.IsControl) || strings.ContainsAny(s, " \\"):
		return "", fmt.Errorf("%q is no address kingo can read. A course's address looks like https://example.edu/abp-fmba-2027.kingo", s)
	case u.User != nil:
		return "", fmt.Errorf("%s has a name and an @ before the server; kingo takes no such address, as it can lead elsewhere than it seems", u.Redacted())
	case u.Scheme == "https":
	case local && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "":
	default:
		return "", fmt.Errorf("%s does not start with https://. kingo gets courses over https only", s)
	}
	return u.String(), nil
}

// List is the list of courses, by name.
type List struct {
	Format  int               `toml:"format"`
	Courses map[string]Listed `toml:"courses"`
	// Bad says why an entry is not in Courses: kingo cannot take it.
	Bad []string `toml:"-"`
}

// ErrNewerList: the list needs a newer kingo.
var ErrNewerList = errors.New("the list of courses needs a newer kingo. Get it with: kingo update")

// ParseList reads the list data; local: the list is on this laptop (the
// tests), and so may name courses there. Fields this kingo does not know
// it skips: a later kingo may add some, and the format rises only for what
// an older kingo must not read (code review of step 5). An entry kingo
// cannot take (a name, address, title or key) goes, and Bad says why: one
// slip of whoever keeps the list does not take the others with it.
func ParseList(data []byte, local bool) (List, error) {
	var l List
	if err := toml.Unmarshal(data, &l); err != nil {
		return List{}, fmt.Errorf("the list of courses is damaged: %w", err)
	}
	switch {
	case l.Format > ListFormat:
		return List{}, ErrNewerList
	case l.Format < 1:
		return List{}, errors.New("the list of courses is damaged: it names no format")
	}
	for _, name := range slices.Sorted(maps.Keys(l.Courses)) {
		c := l.Courses[name]
		var why error
		if err := CheckName(name); err != nil {
			why = fmt.Errorf("%q is no name of a course", name)
		} else if _, err := CheckAddress(c.Address, local); err != nil {
			why = fmt.Errorf("the address of %s: %w", name, err)
		} else if err := CheckText(c.Title, 80); err != nil {
			why = fmt.Errorf("the title of %s: %w", name, err)
		} else if _, err := PublicKey(c.Key); err != nil {
			why = fmt.Errorf("the key of %s: %w", name, err)
		}
		if why != nil {
			l.Bad = append(l.Bad, why.Error())
			delete(l.Courses, name)
			continue
		}
		c.Name = name
		l.Courses[name] = c
	}
	return l, nil
}

// Find is the course name in the list; nil if it is not there.
func (l List) Find(name string) *Listed {
	if c, ok := l.Courses[name]; ok {
		return &c
	}
	return nil
}

// Entry is the course's entry in the list, as its teacher sends it to
// whoever keeps the list, who adds it at the end: address is where the
// teacher uploads the file. name is a name (CheckName): a key of TOML as it
// is.
func Entry(name, title, address, public string) string {
	data, _ := toml.Marshal(Listed{Title: title, Address: address, Key: public})
	return "[courses." + name + "]\n" + string(data)
}
