package migrate

import "testing"

func FuzzSplitStatements(f *testing.F) {
	seeds := []string{
		``,
		`SELECT 1; SELECT 2;`,
		`-- comment ; ignored\nSELECT 'semi;colon';`,
		`/* block ; */ CREATE FUNCTION f() AS $$ BEGIN PERFORM 1; END; $$;`,
		`SELECT $tag$a;b$tag$;`,
		`SELECT "col;name" FROM t;`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, sqlText string) {
		_ = SplitStatements(sqlText)
	})
}

func FuzzRedactDSN(f *testing.F) {
	seeds := []string{
		``,
		`postgres://user:secret@localhost:5432/db?sslmode=disable`,
		`postgres://user@localhost:5432/db?password=secret`,
		`root:secret@tcp(127.0.0.1:3306)/mydb`,
		`host=localhost user=postgres password='my secret' dbname=app`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, dsn string) {
		_ = RedactDSN(dsn)
	})
}
