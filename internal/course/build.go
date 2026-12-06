package course

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// Briefing limits: above them kingo course build warns, because the AI
// reads ai-briefing/ at the start of each session (plan of step 3).
const (
	briefFiles = 50
	briefBytes = 200 << 10
)

// Contents is what kingo course build puts into a course file: the course,
// its folders and its files with their SHA-256.
type Contents struct {
	*Course
	Files map[string]string // path → SHA-256 (hex)
	Dirs  []string          // sorted
	Size  int64
	// Left are what stays out of the file: hidden files and folders, and
	// what is no part of a course; sorted, folders end in /.
	Left     []string
	Warnings []string
}

// Collect reads the course in dir as kingo course build puts it into a
// file: kingo-course.toml and its folders (Parts), without hidden files. A
// link, a name a course cannot hold, two names that are one on a Mac, or
// a course too large stop it. It reads through os.Root, so that nothing
// leads it out of dir.
func Collect(dir string) (*Contents, error) {
	c, err := Load(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	top, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	out := &Contents{Course: c, Files: map[string]string{}}
	seen := map[string]string{}
	var brief int
	var briefSize int64
	add := func(name string, d fs.DirEntry) error {
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a link. A course package holds no links, so put the file itself in its place", name)
		case d.IsDir():
			if why := checkPath(name, true); why != "" {
				return fmt.Errorf("%s %s", name, why)
			}
			out.Dirs = append(out.Dirs, name)
			return remember(seen, name)
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is no file and no folder. A course holds only files and folders", name)
		}
		if why := checkPath(name, false); why != "" {
			return fmt.Errorf("%s %s", name, why)
		}
		if err := remember(seen, name); err != nil {
			return err
		}
		if len(out.Files) == MaxFiles {
			return fmt.Errorf("the course holds more than %d files", MaxFiles)
		}
		sum, n, err := fsx.HashIn(root, name)
		if err != nil {
			return err
		}
		out.Files[name] = sum
		if out.Size += n; out.Size > fetch.MaxTree {
			return fmt.Errorf("the course is larger than %d MB", fetch.MaxTree>>20)
		}
		if strings.HasPrefix(name, "ai-briefing/") {
			brief++
			briefSize += n
		}
		return nil
	}
	for _, e := range top {
		name := e.Name()
		switch {
		case name == SpecFile:
			if err := add(name, e); err != nil {
				return nil, err
			}
		case slices.Contains(Parts, name):
			if e.Type()&fs.ModeSymlink != 0 || !e.IsDir() {
				return nil, fmt.Errorf("%s must be a folder, not a link or a file", name)
			}
			err := fs.WalkDir(root.FS(), name, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if strings.HasPrefix(d.Name(), ".") {
					out.leave(p, d)
					if d.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
				return add(p, d)
			})
			if err != nil {
				return nil, err
			}
		case name == BuiltFile || name == c.Name+".kp" || name == HowToFile:
		default:
			out.leave(name, e)
		}
	}
	slices.Sort(out.Dirs)
	slices.Sort(out.Left)
	hasData := false
	for _, f := range slices.Sorted(maps.Keys(out.Files)) {
		if !strings.HasPrefix(f, DataFolder+"/") {
			continue
		}
		hasData = true
		if err := sqlOnly(root, f); err != nil {
			return nil, err
		}
	}
	if err := checkTemplates(root, &c.Spec, out.Files); err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(c.Commands)) {
		if _, ok := out.Files[c.Commands[name].Run]; !ok {
			return nil, fmt.Errorf("the command %s in [commands] runs %s, but the course does not hold that file", name, c.Commands[name].Run)
		}
	}
	if !c.HasCommands() && slices.ContainsFunc(slices.Collect(maps.Keys(out.Files)), func(f string) bool { return strings.HasPrefix(f, CommandsFolder+"/") }) {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%s/ holds files, but [commands] in %s names none, so no student can run them.", CommandsFolder, SpecFile))
	}
	switch {
	case hasData && !c.HasApps():
		return nil, fmt.Errorf("%s/ needs apps, because its tables go into the PostgreSQL of the apps. Name the apps in [apps] of %s", DataFolder, SpecFile)
	case !hasData && slices.Contains(c.Reset.Parts, DataFolder):
		return nil, fmt.Errorf(`[reset] parts names %q, but %s/ holds no .sql or .csv file`, DataFolder, DataFolder)
	}
	if brief > briefFiles || briefSize > briefBytes {
		out.Warnings = append(out.Warnings, fmt.Sprintf(
			"ai-briefing/ holds %d files (%d KB). The AI reads it at the start of each session, so keep it short. Put the rest into course-material/.",
			brief, (briefSize+1023)>>10))
	}
	return out, nil
}

// leave notes that p stays out of the file; Finder's .DS_Store goes
// without a word.
func (c *Contents) leave(p string, d fs.DirEntry) {
	switch {
	case d.Name() == ".DS_Store":
	case d.IsDir():
		c.Left = append(c.Left, p+"/")
	default:
		c.Left = append(c.Left, p)
	}
}

// Since says which files are new, changed and gone since the last build.
func (c *Contents) Since(b *Built) (added, changed, gone []string) {
	var had map[string]string
	if b != nil {
		had = b.Files
	}
	for _, name := range slices.Sorted(maps.Keys(c.Files)) {
		switch sum, ok := had[name]; {
		case !ok:
			added = append(added, name)
		case sum != c.Files[name]:
			changed = append(changed, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(had)) {
		if _, ok := c.Files[name]; !ok {
			gone = append(gone, name)
		}
	}
	return added, changed, gone
}

// Copy puts the course into dir, a new empty folder, as a student's kingo
// has it after Unpack, but straight from the course folder: for kingo
// course preview, which needs no file (plan of step 3, 3d). Each file must
// still be as Collect found it.
func (c *Contents) Copy(dir string) error {
	src, err := os.OpenRoot(c.Dir)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, d := range c.Dirs {
		if err := dst.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Files)) {
		sum, err := fsx.CopyIn(src, name, dst, name, 0o644, 0o755)
		if err != nil {
			return err
		}
		if sum != c.Files[name] {
			return fmt.Errorf("%s changed while kingo-pod read it. Try again", name)
		}
	}
	return nil
}

// Pack writes the course file to out: signed with key and, if password is
// not "", encrypted with it. Then it opens the file as a student's kingo
// would, and only if that works does out get the file. Each file must
// still be as Collect found it.
func (c *Contents) Pack(out string, key *Key, password string) (*Head, error) {
	payload, err := os.CreateTemp("", "kingo-payload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(payload.Name())
	defer payload.Close()
	sum := sha256.New()
	if err := c.writePayload(io.MultiWriter(payload, sum), password); err != nil {
		return nil, err
	}
	size, err := payload.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if size > fetch.MaxSize {
		return nil, fmt.Errorf("the course package would be larger than %d MB", fetch.MaxSize>>20)
	}
	h := Head{Format: Format, Course: c.Name, Version: c.Spec.Version, Encrypted: password != "",
		Public: base64.StdEncoding.EncodeToString(key.Public), Size: size, SHA256: hex.EncodeToString(sum.Sum(nil))}
	head, err := toml.Marshal(h)
	if err != nil {
		return nil, err
	}
	sig := key.Sign(append([]byte(signedPrefix), head...))

	file, err := os.CreateTemp("", "kingo-course-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := payload.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := writeFile(file, head, sig, payload, size); err != nil {
		return nil, err
	}
	n, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if err := c.verify(file, n, key, password); err != nil {
		return nil, fmt.Errorf("kingo-pod built the package, but its own test of the package failed: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := fsx.Write(out, file, 0o644, 0o755); err != nil {
		return nil, err
	}
	return &h, nil
}

// writePayload writes the course as tar.gz to w, encrypted if password is
// not "": its folders, then its files, in a fixed order and without times
// or owners.
func (c *Contents) writePayload(w io.Writer, password string) error {
	var enc io.WriteCloser
	if password != "" {
		r, err := recipient(password)
		if err != nil {
			return err
		}
		if enc, err = age.Encrypt(w, r); err != nil {
			return err
		}
		w = enc
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	epoch := time.Unix(0, 0)
	for _, d := range c.Dirs {
		if err := tw.WriteHeader(&tar.Header{Name: d + "/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: epoch}); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Files)) {
		if err := c.packFile(tw, root, name, epoch); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if enc != nil {
		return enc.Close()
	}
	return nil
}

func (c *Contents) packFile(tw *tar.Writer, root *os.Root, name string, epoch time.Time) error {
	f, size, err := fsx.OpenIn(root, name)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: size, ModTime: epoch}); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(tw, h), f, size); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != c.Files[name] {
		return fmt.Errorf("%s changed while kingo-pod built the package. Build again", name)
	}
	return nil
}

// verify opens the course file as a student's kingo would, and checks that
// it holds the files Collect found.
func (c *Contents) verify(r io.ReaderAt, size int64, key *Key, password string) error {
	f, err := Check(r, size, Want{Course: c.Name, Public: key.Public})
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "kingo-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	u, err := f.Unpack(tmp, password)
	if err != nil {
		return err
	}
	if !maps.Equal(u.Files, c.Files) {
		return errors.New("the files in the package differ from the files in the course folder")
	}
	return nil
}

// BuiltFile is where kingo course build remembers the last file it built:
// in the course folder, so that it travels with the course (in git, say) to
// a colleague who builds the next one.
const BuiltFile = ".kingo-pod-built"

// Built is what kingo course build remembers of the last file.
type Built struct {
	Version   string    `toml:"version"`
	Changes   string    `toml:"changes"`
	When      time.Time `toml:"built"`
	Public    string    `toml:"public"` // the key it was signed with, base64
	Encrypted bool      `toml:"encrypted"`
	// PasswordCheck is a short text encrypted with the password: the next
	// build tells the password from a typo without keeping the password.
	PasswordCheck string            `toml:"password-check,omitempty"`
	Files         map[string]string `toml:"files"` // path → SHA-256 (hex)
	// Model and Context are the model of the course's key and its context
	// as OpenRouter confirmed them at this build (part 7q): the next build
	// asks again only when they change, so that it works offline too.
	// Only a course that names a model has them, and only a kp that knows
	// models builds such a course.
	Model   string `toml:"model,omitempty"`
	Context int    `toml:"context,omitempty"`
}

const builtHeader = `# kp course build wrote this file. It remembers the last course package:
# its version, its key and its files, so that the next build shows what is
# new. Keep it with the course, also in git. It holds no secret.

`

// LoadBuilt reads dir's .kingo-built; nil if there is none.
func LoadBuilt(dir string) (*Built, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fi, err := root.Lstat(BuiltFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s in %s is not a normal file. Maybe it is a link. Delete it, then build again", BuiltFile, dir)
	}
	data, err := root.ReadFile(BuiltFile)
	if err != nil {
		return nil, err
	}
	var b Built
	if err := decodeStrict(data, &b); err != nil || !version.Valid(b.Version) {
		return nil, fmt.Errorf("%s in %s is damaged. Get it back from git or from the colleague who built the last package", BuiltFile, dir)
	}
	return &b, nil
}

// WriteBuilt writes b to dir's .kingo-built.
func WriteBuilt(dir string, b *Built) error {
	data, err := toml.Marshal(b)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return fsx.WriteFileIn(root, BuiltFile, append([]byte(builtHeader), data...), 0o644, 0o755)
}

// CheckVersion says what to do if v is not above the last file's version.
func (b *Built) CheckVersion(v string) error {
	cmp, err := version.Compare(v, b.Version)
	if err != nil || cmp > 0 {
		return err
	}
	raise := "Raise the version, then build again"
	var x, y, z int
	if n, _ := fmt.Sscanf(b.Version, "%d.%d.%d", &x, &y, &z); n == 3 && fmt.Sprintf("%d.%d.%d", x, y, z) == b.Version {
		raise = fmt.Sprintf("Raise the version, for example to %d.%d.%d for a fix or to %d.%d.0 for new material. Then build again", x, y, z+1, x, y+1)
	}
	return fmt.Errorf("%s says version %s, but the version you built before was %s. Each new package needs a higher version. %s", SpecFile, v, b.Version, raise)
}

// NewPasswordCheck makes the PasswordCheck for password.
func NewPasswordCheck(password string) (string, error) {
	r, err := recipient(password)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, r)
	if err != nil {
		return "", err
	}
	if _, err := io.WriteString(w, passwordCheckText); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

const passwordCheckText = "kingo"

// HasPassword says whether password is the one of the last file.
func (b *Built) HasPassword(password string) bool {
	data, err := base64.StdEncoding.DecodeString(b.PasswordCheck)
	if err != nil || password == "" {
		return false
	}
	id, err := identity(password)
	if err != nil {
		return false
	}
	r, err := age.Decrypt(bytes.NewReader(data), id)
	if err != nil {
		return false
	}
	text, err := io.ReadAll(io.LimitReader(r, 64))
	return err == nil && string(text) == passwordCheckText
}

// NewPassword makes a password for a course: 16 letters and digits in
// groups of four, without 0, 1, l and o, which look alike (80 bits).
func NewPassword() string {
	const abc = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 16)
	rand.Read(b)
	var s strings.Builder
	for i, x := range b {
		if i > 0 && i%4 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(abc[int(x)%len(abc)])
	}
	return s.String()
}

// CheckPassword says why a teacher's own password does not do.
func CheckPassword(p string) error {
	switch {
	case len([]rune(p)) < 10:
		return errors.New("a password needs at least 10 characters")
	case strings.ContainsFunc(p, hidden):
		return errors.New("the password holds a character that does not show")
	}
	return nil
}

// sqlOnly says whether the course data file f, if it is a .sql file, runs
// SQL only: psql takes a line that starts with a backslash as a command of
// its own (Frank, 2 Dec, on the code review of 4g).
func sqlOnly(root *os.Root, f string) error {
	if !strings.HasSuffix(f, ".sql") {
		return nil
	}
	r, err := root.Open(f)
	if err != nil {
		return err
	}
	defer r.Close()
	n, err := apps.PsqlCommand(r)
	if err == nil && n > 0 {
		err = fmt.Errorf("line %d of %s starts with \\, so psql would take it as a command of its own. Course data may hold SQL only. Write the line as SQL", n, f)
	}
	return err
}

// checkTemplates checks the course's templates: each for an app of the
// course, with an ID of its own.
func checkTemplates(root *os.Root, c *Spec, files map[string]string) error {
	seen := map[string]string{} // "n8n/<id>" → its file
	for _, f := range slices.Sorted(maps.Keys(files)) {
		parts := strings.Split(f, "/")
		if parts[0] != TemplatesFolder || len(parts) != 3 {
			continue
		}
		app := parts[1]
		if !slices.Contains(c.Apps.On, app) {
			return fmt.Errorf("%s is a template for %s, but on in [apps] of %s does not name %s", f, app, SpecFile, app)
		}
		data, err := root.ReadFile(f)
		if err != nil {
			return err
		}
		id, err := apps.TemplateID(app, data)
		if err == nil && app == "langflow" {
			err = apps.FlowIDProblem(id)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		if other, ok := seen[app+"/"+id]; ok {
			return fmt.Errorf("%s and %s have the same id %s. Each template needs an id of its own", other, f, id)
		}
		seen[app+"/"+id] = f
	}
	return nil
}
