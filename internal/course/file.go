package course

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// A course file (<course>.kingo) is a tar, not compressed, of three parts in
// this order (plan of step 3, "Wie die Kurs-Datei aussieht"):
//
//	kingo-file.toml  the head: course, version, the teacher's public key,
//	                 and the size and SHA-256 of the payload
//	signature        ed25519 over signedPrefix and the head, byte for byte
//	payload          the course folder as tar.gz; with a password, in age
//
// The signature covers the head, and through its SHA-256 the payload, also
// when the payload is encrypted: everyone in the class knows the password,
// so only the signature shows who built the file (Skizze, Runde 34, C).
// Head and signature come first, so that kingo knows from the first few KB
// whose a file is and whether it is new.
const (
	Format       = 1
	signedPrefix = "kingo-course-file/1\n"
	partHead     = "kingo-file.toml"
	partSig      = "signature"
	partPayload  = "payload"
	maxHead      = 4 << 10
	maxTail      = 64 << 10 // what may follow the end of the payload's tar: padding

	// MaxFiles is the most files a course may hold (plan of step 3). Its
	// payload is at most fetch.MaxSize, unpacked at most fetch.MaxTree, as
	// for a program.
	MaxFiles = 10_000

	// scrypt: 2^18 takes about a second (age's default). kingo takes up to
	// 2^20 from a file, so that no file keeps it busy for long.
	workFactor    = 18
	maxWorkFactor = 20
)

// Head is the first part of a course file.
type Head struct {
	Format    int    `toml:"format"`
	Course    string `toml:"course"`
	Version   string `toml:"version"`
	Encrypted bool   `toml:"encrypted"`
	Public    string `toml:"public"` // the teacher's key, base64
	Size      int64  `toml:"payload-size"`
	SHA256    string `toml:"payload-sha256"` // hex
}

// Reserved are the names of what kingo itself writes into each project's
// from-kingo/ folders, by their place in a course: a course file there
// would take their place (internal/project).
var Reserved = []string{"ai-briefing/look-at-pages.md", "ai-skills/write-notes-for-next-session"}

var (
	// ErrHave means the file holds the version kingo has, with the same
	// content: nothing is new.
	ErrHave = errors.New("kingo-pod has this version of the course already")
	// ErrPassword means the password does not open the file.
	ErrPassword = errors.New("the password does not open the course")
)

// NewerError means the file needs a newer kingo.
type NewerError struct{ Course, Version string }

func (e *NewerError) Error() string {
	what := "this course package"
	if e.Course != "" && e.Version != "" {
		what = "version " + e.Version + " of the course " + e.Course
	}
	return what + " needs a newer kingo-pod. Get it with: kp update"
}

// RefusedError says why kingo does not take a course file. Again: a new
// download may help.
type RefusedError struct {
	Why   string
	Again bool
}

func (e *RefusedError) Error() string {
	s := "kingo-pod does not take this course package: " + e.Why
	if e.Again {
		s += ". Download it again"
	}
	return s
}

func refused(format string, a ...any) error {
	return &RefusedError{Why: fmt.Sprintf(format, a...)}
}

// refusedAgain is refused for a file a new download may mend.
func refusedAgain(why string) error {
	return &RefusedError{Why: why, Again: true}
}

var errShort = refusedAgain("it is cut short")

// PublicKey is a teacher's key in base64, as a file's head and
// courses.toml keep it.
func PublicKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("the key is damaged")
	}
	return b, nil
}

// validVersion: a version like 1.2.3, short enough to show.
func validVersion(v string) bool {
	return version.Valid(v) && len(v) <= 40
}

// decodeStrict decodes data into v and refuses fields v does not have.
func decodeStrict(data []byte, v any) error {
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// recipient encrypts a course with password; identity opens it again.
func recipient(password string) (*age.ScryptRecipient, error) {
	r, err := age.NewScryptRecipient(password)
	if err != nil {
		return nil, err
	}
	r.SetWorkFactor(workFactor)
	return r, nil
}

func identity(password string) (*age.ScryptIdentity, error) {
	id, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, err
	}
	id.SetMaxWorkFactor(maxWorkFactor)
	return id, nil
}

// Want is what kingo knows of a course before it opens a file of it: at a
// first install nothing; later the course's name, the teacher's public key,
// and the version kingo took last, with its payload's SHA-256.
type Want struct {
	Course      string
	Public      ed25519.PublicKey
	After       string
	AfterSHA256 string
}

// File is a course file whose head, signature and payload Check checked.
type File struct {
	Head
	Key  ed25519.PublicKey
	r    io.ReaderAt
	size int64
}

// Check reads the course file in r (size bytes) and checks what it can
// without the password, in this order: its parts, the format, the key, the
// signature, the course, the version, the payload's SHA-256 (plan of step
// 3). The first check that fails stops it. A file with the version want
// names and the same payload gives ErrHave.
func Check(r io.ReaderAt, size int64, want Want) (*File, error) {
	tr := tar.NewReader(io.NewSectionReader(r, 0, size))
	h, raw, sig, err := readHead(tr)
	if err != nil {
		return nil, err
	}
	pub, err := PublicKey(h.Public)
	if err != nil {
		return nil, refused("its key is damaged")
	}
	if want.Public != nil && !bytes.Equal(pub, want.Public) {
		return nil, refused("it is signed with the key %s, but your course has the key %s. If your teacher made a new key, ask your teacher how to go on",
			Fingerprint(pub), Fingerprint(want.Public))
	}
	if !ed25519.Verify(pub, append([]byte(signedPrefix), raw...), sig) {
		return nil, refused("its signature does not fit. Someone changed it after it was built")
	}
	if CheckName(h.Course) != nil {
		return nil, refused("its course name is damaged")
	}
	if want.Course != "" && h.Course != want.Course {
		return nil, refused("it holds the course %s instead of %s", h.Course, want.Course)
	}
	if !validVersion(h.Version) {
		return nil, refused("its version is damaged")
	}
	if sum, err := hex.DecodeString(h.SHA256); err != nil || len(sum) != sha256.Size || h.Size < 0 || h.Size > fetch.MaxSize {
		return nil, refused("its head is damaged")
	}
	if want.After != "" {
		cmp, err := version.Compare(h.Version, want.After)
		switch {
		case err != nil:
			return nil, refused("its version is damaged")
		case cmp < 0:
			return nil, refused("it holds version %s of %s, which is older than your version %s. kingo-pod never goes back to an older version", h.Version, h.Course, want.After)
		case cmp == 0 && h.SHA256 == want.AfterSHA256:
			return nil, ErrHave
		case cmp == 0:
			return nil, refused("it holds version %s of %s again, but its content is not the same as in your version %s. Ask your teacher to raise the version number",
				h.Version, h.Course, want.After)
		}
	}
	payload, err := nextPart(tr, partPayload)
	if err != nil {
		return nil, err
	}
	if payload.Size != h.Size {
		return nil, refused("its parts do not fit together")
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, tr); err != nil {
		return nil, errShort
	}
	if hex.EncodeToString(sum.Sum(nil)) != h.SHA256 {
		return nil, refusedAgain("its content does not fit its signature")
	}
	if _, err := tr.Next(); err != io.EOF {
		return nil, refused("it holds more than a course package does")
	}
	return &File{Head: h, Key: pub, r: r, size: size}, nil
}

// PeekHead reads the head of the course file in r, unchecked: only so
// that kingo knows which course it is, and what it knows of it, before
// Check checks the file against that.
func PeekHead(r io.Reader) (Head, error) {
	h, _, _, err := readHead(tar.NewReader(r))
	if err == nil && CheckName(h.Course) != nil {
		err = refused("its course name is damaged")
	}
	return h, err
}

// readHead reads the first two parts, the head and its signature. The
// format comes first, so that a newer one says so.
func readHead(tr *tar.Reader) (h Head, raw, sig []byte, err error) {
	if raw, err = readPart(tr, partHead, maxHead); err != nil {
		return h, nil, nil, err
	}
	if sig, err = readPart(tr, partSig, ed25519.SignatureSize); err != nil {
		return h, nil, nil, err
	}
	if len(sig) != ed25519.SignatureSize {
		return h, nil, nil, refused("its signature is damaged")
	}
	var f struct {
		Format  int    `toml:"format"`
		Course  string `toml:"course"`
		Version string `toml:"version"`
	}
	if err := toml.Unmarshal(raw, &f); err != nil {
		return h, nil, nil, refused("its head is damaged")
	}
	if f.Format > Format {
		e := &NewerError{}
		if CheckName(f.Course) == nil && validVersion(f.Version) {
			e.Course, e.Version = f.Course, f.Version
		}
		return h, nil, nil, e
	}
	if f.Format != Format {
		return h, nil, nil, refused("its head is damaged")
	}
	if err := decodeStrict(raw, &h); err != nil {
		return h, nil, nil, refused("its head is damaged")
	}
	return h, raw, sig, nil
}

// nextPart moves to the next part, which must be the file name.
func nextPart(tr *tar.Reader, name string) (*tar.Header, error) {
	hd, err := tr.Next()
	switch {
	case err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF):
		return nil, errShort
	case err != nil || hd.Name != name || hd.Typeflag != tar.TypeReg:
		return nil, refused("it is no kingo-pod course package")
	}
	return hd, nil
}

func readPart(tr *tar.Reader, name string, max int64) ([]byte, error) {
	hd, err := nextPart(tr, name)
	if err != nil {
		return nil, err
	}
	if hd.Size > max {
		return nil, refused("it is no kingo-pod course package")
	}
	data, err := io.ReadAll(tr)
	if err != nil {
		return nil, errShort
	}
	return data, nil
}

// Unpacked is a course in a folder.
type Unpacked struct {
	Spec  Spec
	Files map[string]string // path → SHA-256 (hex), of each file
}

// Unpack puts the course into dir, a new empty folder, and checks it: the
// payload once more as it reads it (the file may have changed since Check),
// and its kingo-course.toml, which must hold the version of the head. If the
// file is encrypted, password opens it; a wrong one gives ErrPassword.
// After an error dir holds a part of the course: make dir with
// fsx.ReplaceDir, which drops it.
func (f *File) Unpack(dir, password string) (*Unpacked, error) {
	tr := tar.NewReader(io.NewSectionReader(f.r, 0, f.size))
	for _, name := range []string{partHead, partSig, partPayload} {
		if _, err := nextPart(tr, name); err != nil {
			return nil, err
		}
	}
	sum := sha256.New()
	raw := io.TeeReader(tr, sum)
	in := raw
	if f.Encrypted {
		if password == "" {
			return nil, ErrPassword
		}
		id, err := identity(password)
		if err != nil {
			return nil, err
		}
		in, err = age.Decrypt(raw, id)
		if errors.Is(err, age.ErrIncorrectIdentity) {
			return nil, ErrPassword
		}
		if err != nil {
			return nil, refusedAgain("it cannot be decrypted")
		}
	}
	files, err := unpackPayload(in, dir)
	if err != nil {
		return nil, err
	}
	// the rest: so that age checks its last part, and the sum covers all
	if _, err := io.Copy(io.Discard, in); err != nil {
		return nil, refusedAgain("its content is damaged")
	}
	if _, err := io.Copy(io.Discard, raw); err != nil {
		return nil, errShort
	}
	if hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
		return nil, refusedAgain("it changed while kingo-pod read it")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := root.ReadFile(SpecFile)
	if err != nil {
		return nil, err
	}
	spec, err := Parse(data)
	var later *LaterError
	switch {
	case errors.As(err, &later):
		return nil, &NewerError{Course: f.Course, Version: f.Version}
	case err != nil:
		return nil, refused("%v", err)
	case spec.Version != f.Version:
		return nil, refused("its %s says version %s, but its head says version %s", SpecFile, spec.Version, f.Version)
	}
	return &Unpacked{Spec: spec, Files: files}, nil
}

// unpackPayload unpacks the course's tar.gz into dir, through os.Root, and
// only files and folders that a course may hold (checkPath): no links, no
// hidden files, no two names that are one on a Mac. It returns the files
// with their SHA-256.
func unpackPayload(r io.Reader, dir string) (map[string]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, refused("its content is damaged")
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	entries := map[string]bool{}
	seen := map[string]string{}
	var total int64
	for {
		hd, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, refused("its content is damaged")
		}
		isDir := hd.Typeflag == tar.TypeDir
		name := hd.Name
		if isDir {
			name = strings.TrimSuffix(name, "/")
		}
		if hd.Typeflag != tar.TypeReg && !isDir {
			return nil, refused("it holds %q, which is no file and no folder. It may be a link. A course holds only files and folders", name)
		}
		if why := checkPath(name, isDir); why != "" {
			return nil, refused("it holds %q, which %s", name, why)
		}
		if entries[name] {
			return nil, refused("it holds %q twice", name)
		}
		entries[name] = true
		if len(entries) > 2*MaxFiles {
			return nil, refused("it holds more than %d files", MaxFiles)
		}
		if err := remember(seen, name); err != nil {
			return nil, refused("%v", err)
		}
		if isDir {
			if err := root.MkdirAll(name, 0o755); err != nil {
				return nil, err
			}
			continue
		}
		if len(files) == MaxFiles {
			return nil, refused("it holds more than %d files", MaxFiles)
		}
		if hd.Size > fetch.MaxTree-total {
			return nil, refused("it is larger than %d MB unpacked", fetch.MaxTree>>20)
		}
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return nil, err
		}
		out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		w := &writeErr{w: out}
		n, err := io.Copy(io.MultiWriter(w, h), tr)
		total += n
		cerr := out.Close()
		switch {
		case w.err != nil: // this laptop (a full disk), not the file
			return nil, w.err
		case err != nil:
			return nil, refused("its content is damaged")
		case cerr != nil:
			return nil, cerr
		}
		files[name] = hex.EncodeToString(h.Sum(nil))
	}
	if _, ok := files[SpecFile]; !ok {
		return nil, refused("it has no %s", SpecFile)
	}
	n, err := io.Copy(io.Discard, io.LimitReader(gz, maxTail+1))
	if err != nil {
		return nil, refused("its content is damaged")
	}
	if n > maxTail {
		return nil, refused("it holds more than its files")
	}
	return files, nil
}

// writeErr keeps the error of writing to w, so that a full disk does not
// count as a damaged file.
type writeErr struct {
	w   io.Writer
	err error
}

func (e *writeErr) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil && e.err == nil {
		e.err = err
	}
	return n, err
}

// checkPath says why name, a path in a course with / between its parts,
// cannot be in a course file, or "" if it can.
func checkPath(name string, dir bool) string {
	switch {
	case !utf8.ValidString(name):
		return "is not a name kingo-pod can show"
	case strings.ContainsFunc(name, hidden):
		return "holds a character that does not show"
	case strings.Contains(name, `\`):
		return `holds a \`
	case !fs.ValidPath(name) || name == ".":
		return "leads out of the course folder"
	}
	parts := strings.Split(name, "/")
	for _, p := range parts {
		if strings.HasPrefix(p, ".") {
			return "is hidden, because its name starts with a dot"
		}
	}
	switch {
	case name == SpecFile && dir:
		return "must be a file"
	case name == SpecFile:
		return ""
	case !slices.Contains(Parts, parts[0]):
		return "is no part of a course. A course holds " + SpecFile + ", " + strings.Join(Parts, "/, ") + "/"
	case len(parts) == 1 && !dir:
		return "must be a folder"
	case parts[0] == DataFolder:
		return checkData(parts, dir)
	case parts[0] == TemplatesFolder:
		return checkTemplate(parts, dir)
	}
	key := fold(name) // as a Mac compares names
	for _, r := range Reserved {
		if r = fold(r); key == r || strings.HasPrefix(key, r+"/") {
			return "is the name of a file kingo-pod writes into each project itself. Name yours another way"
		}
	}
	return ""
}

// checkTemplate checks a name in app-templates/: a folder for each app, in
// it .json files.
func checkTemplate(parts []string, dir bool) string {
	switch {
	case len(parts) == 1:
		return ""
	case !slices.Contains(apps.ItemApps, parts[1]):
		return "is no app kingo-pod puts templates into. " + TemplatesFolder + "/ holds n8n/ and langflow/"
	case len(parts) == 2 && !dir:
		return "must be a folder: " + TemplatesFolder + "/n8n/ or " + TemplatesFolder + "/langflow/"
	case len(parts) == 2:
		return ""
	case dir || len(parts) > 3:
		return "is a folder in " + TemplatesFolder + "/" + parts[1] + "/, which holds only .json files"
	case !strings.HasSuffix(parts[2], ".json"):
		return "is no .json file. " + TemplatesFolder + "/" + parts[1] + "/ holds workflows and flows as the apps' APIs give them"
	}
	return ""
}

// checkData checks a name in course-data/: .sql and .csv files, no
// folders; a .csv file names its table.
func checkData(parts []string, dir bool) string {
	name := parts[len(parts)-1]
	switch {
	case len(parts) == 1:
		return ""
	case dir || len(parts) > 2:
		return "is a folder in " + DataFolder + "/, which holds only .sql and .csv files"
	case strings.HasSuffix(name, ".sql"):
		return ""
	case strings.HasSuffix(name, ".csv"):
		if _, _, ok := apps.CSVTable(name); !ok {
			return "names no table. A .csv file goes into the table of its name, for example mails.csv into the table mails, or mail.inbox.csv into the table inbox of the schema mail. A name holds only a to z, 0 to 9 and _"
		}
		return ""
	}
	return "is neither .sql nor .csv. " + DataFolder + "/ holds the course's tables. kingo-pod runs the .sql files and loads the .csv files"
}

// remember adds name and each folder on its way to seen. Two names that
// differ only in case or in the form of a letter (é as one character or
// two) are one file on a Mac (APFS), and an error here.
func remember(seen map[string]string, name string) error {
	parts := strings.Split(name, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		key := fold(p)
		if had, ok := seen[key]; ok && had != p {
			return fmt.Errorf("%q and %q would be one file on a Mac. Rename one of them", had, p)
		}
		seen[key] = p
	}
	return nil
}

// fold is name as a Mac (APFS) compares names: without case, and é as
// one character.
func fold(name string) string { return cases.Fold().String(norm.NFC.String(name)) }

// writeFile writes the three parts of a course file to w.
func writeFile(w io.Writer, head, sig []byte, payload io.Reader, size int64) error {
	tw := tar.NewWriter(w)
	for _, p := range []struct {
		name string
		size int64
		r    io.Reader
	}{
		{partHead, int64(len(head)), bytes.NewReader(head)},
		{partSig, int64(len(sig)), bytes.NewReader(sig)},
		{partPayload, size, payload},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: p.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: p.size, ModTime: time.Unix(0, 0)}); err != nil {
			return err
		}
		if _, err := io.CopyN(tw, p.r, p.size); err != nil {
			return err
		}
	}
	return tw.Close()
}
