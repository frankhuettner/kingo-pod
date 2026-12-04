package course

import (
	_ "embed"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// HowToFile is the page kp course new writes into the course folder: how
// the teacher publishes the course, step by step, with pictures (Frank, 4
// Dec 2026: "statt README eher ein HOW TO B...", "build what. by whom?",
// "vielleicht ist eine gut illustrierte html besser"). It never goes to the
// students: Collect leaves it out without a word.
const HowToFile = "HOW-TEACHERS-PUBLISH-THIS-COURSE.html"

//go:embed howto.html
var howTo string

// HowTo is the page for the course name; installer is the address of
// install.sh, for the line of the students who have no kingo-pod yet.
func HowTo(name, installer string) string {
	// the package's name fits its box in the first picture, also with the
	// longest name CheckName allows (Frank, 4 Dec 2026, on a name that
	// filled the box: "sieht nicht so schön aus")
	font := 13
	if len(name+".kp") > 26 {
		font = 11
	}
	return strings.NewReplacer("{{COURSE}}", name, "{{INSTALLER}}", installer, "{{FILEFONT}}", strconv.Itoa(font)).Replace(howTo)
}

// WriteHowTo writes the page into the course folder dir.
func WriteHowTo(dir, installer string) error {
	return os.WriteFile(filepath.Join(dir, HowToFile), []byte(HowTo(filepath.Base(dir), installer)), 0o644)
}
