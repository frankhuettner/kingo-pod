package course

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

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
	Title   string `toml:"title"`
	Address string `toml:"address"` // of its file: https://…/abp-fmba-2027.kingo
	Key     string `toml:"key"`     // its teacher's public key, in base64, as kingo keeps it
}

// List is the list of courses, by name.
type List struct {
	Format  int               `toml:"format"`
	Courses map[string]Listed `toml:"courses"`
}

// ErrNewerList: the list needs a newer kingo.
var ErrNewerList = errors.New("the list of courses needs a newer kingo. Get it with: kingo update")

// ParseList reads the list data. A course in it that is not right (a
// name, address or key kingo cannot take) makes the whole list wrong:
// whoever keeps it sees that at once.
func ParseList(data []byte) (List, error) {
	var l List
	d := toml.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&l); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			var newer struct {
				Format int `toml:"format"`
			}
			if toml.Unmarshal(data, &newer) == nil && newer.Format > ListFormat {
				return List{}, ErrNewerList
			}
		}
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
		u, err := url.Parse(c.Address)
		switch {
		case CheckName(name) != nil:
			return List{}, fmt.Errorf("the list of courses is damaged: %q is no name of a course", name)
		case err != nil || u.Host == "" || u.User != nil || !(u.Scheme == "https" || u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != ""):
			// http only on this laptop, as for any course file (the tests)
			return List{}, fmt.Errorf("the list of courses is damaged: %s has the address %q, not one with https://", name, c.Address)
		case strings.TrimSpace(c.Title) == "":
			return List{}, fmt.Errorf("the list of courses is damaged: %s has no title", name)
		}
		if _, err := PublicKey(c.Key); err != nil {
			return List{}, fmt.Errorf("the list of courses is damaged: the key of %s: %w", name, err)
		}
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
