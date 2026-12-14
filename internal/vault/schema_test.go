package vault

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestOpenRefusesNewerSchemaWithHint(t *testing.T) {
	dir := t.TempDir()
	v, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.DB.Exec(fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion()+1)); err != nil {
		t.Fatal(err)
	}
	v.Close()

	_, err = Open(dir)
	var tooNew *SchemaTooNewError
	if !errors.As(err, &tooNew) {
		t.Fatalf("Open = %v, want SchemaTooNewError", err)
	}
	if tooNew.Vault != SchemaVersion()+1 || tooNew.Known != SchemaVersion() {
		t.Fatalf("got %+v", tooNew)
	}
	for _, want := range []string{"which -a chatvault", "make install", "chatvault update"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error lacks %q: %v", want, err)
		}
	}
}
