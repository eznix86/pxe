package answers

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSavedAnswersArePrivateToTheUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pxe", "answers.json")
	host := "box"
	if err := (Store{Path: path}).Save(Saved{Hostname: &host}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", name, info.Mode(), err)
		}
	}
}

func TestAMissingFileIsNotAnError(t *testing.T) {
	saved, err := Store{Path: filepath.Join(t.TempDir(), "none.json")}.Load()
	if err != nil || saved != (Saved{}) {
		t.Fatalf("%+v, %v", saved, err)
	}
}

func TestABrokenFileIsReportedAndGivesNoAnswers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "answers.json")
	if err := os.WriteFile(path, []byte(`{"hostname":"box",`), 0o600); err != nil {
		t.Fatal(err)
	}
	saved, err := Store{Path: path}.Load()
	if err == nil || saved != (Saved{}) {
		t.Fatalf("%+v, %v", saved, err)
	}
}
