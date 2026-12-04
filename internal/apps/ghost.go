package apps

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// A ghost is a container that Podman's storage still holds under one of
// kingo's names, though Podman itself no longer knows it: what an unclean
// shutdown of Windows or the Mac left while Podman was writing. It never
// runs; it only takes its name, and podman run fails on that name. kingo
// 1.x saw it under WSL (14 Sep 2026: "the container name … is already in
// use … by an external entity"; reinstalling Ubuntu did not help) and
// cleared it in heal_ghost_containers, as kingo does here.

// GhostError: Podman cannot remove a ghost.
type GhostError struct {
	Name string
	Said string // what Podman said
}

func (e *GhostError) Error() string {
	return fmt.Sprintf("%s cannot start. An unclean shutdown left a dead container with that name in Podman's storage, and Podman cannot remove it. "+
		"Podman said: %s. Your work is not in that container. Send this message to your teacher. "+
		"Do not run podman system reset, because that deletes the data of all apps", e.Name, e.Said)
}

// healGhost removes the ghost called name, if there is one, and reports
// whether it did; podman run failed on that name just now. A container
// that Podman knows it never touches, nor anything when Podman cannot
// list its containers.
func (m *Manager) healGhost(ctx context.Context, name string) (bool, error) {
	// first all that the storage holds, then those Podman knows: so a
	// container made in between is never taken for a ghost (1.x)
	all, err := output(ctx, m.Podman, nil, "ps", "-a", "--external", "--format", "{{.ID}} {{.Names}}")
	if err != nil {
		return false, nil
	}
	known, err := output(ctx, m.Podman, nil, "ps", "-a", "--format", "{{.Names}}")
	if err != nil || slices.Contains(strings.Fields(string(known)), name) {
		return false, nil
	}
	id := ""
	for _, l := range strings.Split(string(all), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[1] == name {
			id = f[0]
		}
	}
	if id == "" {
		return false, nil
	}
	// rm, then rm -f: they fail in different places. rm deletes the whole
	// layer, unless Podman counts it as mounted; rm -f then forces that,
	// but fails on leftovers in it ("directory not empty"; a student's,
	// 15 Sep 2026). Neither touches a volume.
	_, err = output(ctx, m.Podman, nil, "rm", id)
	if err != nil {
		_, err = output(ctx, m.Podman, nil, "rm", "-f", id)
	}
	// the name, not the exit status: rm -f says 0 for an ID it no longer
	// finds, while the name may still be taken
	still, lerr := output(ctx, m.Podman, nil, "ps", "-a", "--external", "--format", "{{.Names}}")
	if lerr == nil && !slices.Contains(strings.Fields(string(still)), name) {
		m.say("kingo-pod cleared what an unclean shutdown had left of %s.", name)
		return true, nil
	}
	said := "it is still there"
	if pe, ok := err.(*PodmanError); ok && pe.Said != "" {
		said = pe.Said
	}
	return false, &GhostError{Name: name, Said: said}
}
