package migrate

import "testing"

func TestSplitStatementsHandlesQuotesCommentsAndDollarBlocks(t *testing.T) {
	sql := `-- line comment with ; semicolon
CREATE TABLE a (id int);
/* block comment ; */
INSERT INTO a VALUES ('x;y');
DO $$
BEGIN
  PERFORM 1;
END $$;
SELECT "col;name" FROM a;`
	stmts := splitStatements(sql)
	if len(stmts) != 4 {
		t.Fatalf("expected 4 statements, got %d: %#v", len(stmts), stmts)
	}
	if stmts[0] != "-- line comment with ; semicolon\nCREATE TABLE a (id int)" {
		t.Errorf("unexpected stmt 0: %q", stmts[0])
	}
	if stmts[2] != "DO $$\nBEGIN\n  PERFORM 1;\nEND $$" {
		t.Errorf("unexpected stmt 2: %q", stmts[2])
	}
}

func TestLoadContainsProductionFeaturesMigration(t *testing.T) {
	mods, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	found := false
	for _, m := range mods {
		if m.Version == "000006" {
			found = true
			if m.SQL == "" {
				t.Fatal("migration 000006 has empty SQL")
			}
		}
	}
	if !found {
		t.Fatal("migration 000006 not found")
	}
}
