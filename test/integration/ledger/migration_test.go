package ledger_test

import (
	"bytes"
	"os"
	"testing"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMigrationContract(t *testing.T) {
	ddl := read(t, "contracts/ledger.sql")
	migration := read(t, "migrations/001_ledger.sql")
	if !bytes.HasPrefix(migration, bytes.TrimSuffix(ddl, []byte("COMMIT;\n"))) {
		t.Fatal("ledger DDL drifted from the contract")
	}
}
