// Package handoff is what Rapid Bridge Setup, running as an administrator,
// leaves for the installer's part that runs as the person signed in: the
// programs it downloaded and checked, waiting in a folder only
// administrators can write, to be copied into that person's Documents
// folder and opened there.
//
// The administrator may be someone else (IT typing their password at
// Windows' prompt), so Setup can't save into the right Documents folder or
// open a program with the person's own rights itself.
//
// Setup writes the value SetupHandoff of HKLM\SOFTWARE\RapidBridge, which
// only administrators can change. The nonce ties it to one run of the
// installer.
package handoff

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// FolderPrefix starts the name of the folder Setup makes in ProgramData
// for each run; the rest of the name is random.
const FolderPrefix = "RapidBridge-download-"

// NonceRE is the form of a nonce.
var NonceRE = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)

var sha256RE = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// File is one downloaded program, checked once already. The installer
// checks its size and SHA-256 again as it copies it.
type File struct {
	Name     string `json:"name"`      // the program's name, for messages
	FileName string `json:"file_name"` // in Folder, and the name to save it as
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Open     bool   `json:"open"` // the person asked to open it
}

type Handoff struct {
	Nonce  string `json:"nonce"`
	Folder string `json:"folder"` // ProgramData\RapidBridge-download-…
	Files  []File `json:"files"`
	// SaveTo is the folder the person chose for the files; "" is their
	// Documents folder.
	SaveTo string `json:"save_to,omitempty"`
}

// ErrNone is a value left for another run of the installer, or none.
var ErrNone = errors.New("nothing was left for this run of the installer")

// Read returns what value holds for nonce. programData is the ProgramData
// folder: Folder must be a folder in it named FolderPrefix…, and each file
// a plain name in Folder.
func Read(value, nonce, programData string) (*Handoff, error) {
	if value == "" {
		return nil, ErrNone
	}
	var h Handoff
	if err := json.Unmarshal([]byte(value), &h); err != nil {
		return nil, fmt.Errorf("what Rapid Bridge Setup left could not be read: %w", err)
	}
	if h.Nonce != nonce || !NonceRE.MatchString(nonce) {
		return nil, ErrNone
	}
	if len(h.Files) == 0 {
		return &h, nil
	}
	if h.SaveTo != "" && !filepath.IsAbs(h.SaveTo) {
		return nil, fmt.Errorf("unexpected folder to save in %q", h.SaveTo)
	}
	dir, base := filepath.Split(filepath.Clean(h.Folder))
	if !strings.EqualFold(filepath.Clean(dir), filepath.Clean(programData)) || !strings.HasPrefix(base, FolderPrefix) || len(base) == len(FolderPrefix) {
		return nil, fmt.Errorf("unexpected download folder %q", h.Folder)
	}
	for _, f := range h.Files {
		if err := f.check(); err != nil {
			return nil, err
		}
	}
	return &h, nil
}

func (f File) check() error {
	name := f.FileName
	if name == "" || filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, `/\:`) {
		return fmt.Errorf("bad file name %q", name)
	}
	if f.Size <= 0 {
		return fmt.Errorf("%s: no size", name)
	}
	if !sha256RE.MatchString(f.SHA256) {
		return fmt.Errorf("%s: bad SHA-256", name)
	}
	return nil
}

// Path is where the file waits.
func (h *Handoff) Path(f File) string { return filepath.Join(h.Folder, f.FileName) }

// Encode is the value to save.
func (h *Handoff) Encode() (string, error) {
	if h.Files == nil {
		h.Files = []File{}
	}
	b, err := json.Marshal(h)
	return string(b), err
}
