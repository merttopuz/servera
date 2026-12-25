package agent

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/servera-build/servera/internal/dbengine"
)

// What the facts promise, the agent can do.
func TestImportCommandPerEngine(t *testing.T) {
	for _, engine := range []string{dbengine.Postgres, dbengine.MySQL, dbengine.Redis, dbengine.Mongo} {
		if _, err := importCommand(engine); (err == nil) != dbengine.Of(engine).ImportFromURL {
			t.Errorf("%s: import error %v, facts %+v", engine, err, dbengine.Of(engine))
		}
	}
}

// The source's roles arrive whatever its superuser is called: PostgreSQL 16 and later write down who
// granted a membership, and take only a grantor that may grant it. So do those of a dump (ADR 0123).
func TestPostgresImportRoles(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	for name, script := range map[string]string{
		"pg_dumpall": `cat <<'SQL'
-- Roles
CREATE ROLE postgres;
ALTER ROLE postgres WITH SUPERUSER;
CREATE ROLE "a b";
CREATE ROLE servera_reader;
ALTER ROLE servera_reader WITH LOGIN BYPASSRLS PASSWORD 'SCRAM-SHA-256$x';
GRANT pg_read_all_data TO servera_reader WITH INHERIT TRUE GRANTED BY postgres;
GRANT "a b" TO servera_reader WITH ADMIN OPTION, INHERIT TRUE GRANTED BY "the ""boss""";
GRANT pg_monitor TO "a b";
SQL`,
		"pg_dump": `echo "SELECT 1;"`,
		"psql":    `case "$*" in *-At*) ;; *) cat >"$LOADED" ;; esac`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	loaded := filepath.Join(dir, "loaded.sql")
	run := func(script string) []byte {
		cmd := exec.Command(bash, "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "LOADED="+loaded, "SOURCE_URL=postgres://x/app",
			"POSTGRES_USER=umami", "POSTGRES_PASSWORD=x", "POSTGRES_DB=umami")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return out
	}
	check := func(what, sql, end string) {
		var got []string
		for _, l := range strings.Split(sql, "\n") {
			if strings.HasPrefix(l, "GRANT") {
				got = append(got, l)
			}
		}
		want := []string{"GRANT pg_read_all_data TO servera_reader WITH INHERIT TRUE;", `GRANT "a b" TO servera_reader WITH ADMIN OPTION, INHERIT TRUE;`, `GRANT pg_monitor TO "a b";`}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: got\n%s", what, strings.Join(got, "\n"))
		}
		if !strings.Contains(sql, "CREATE ROLE servera_reader; EXCEPTION") || !strings.Contains(sql, end) {
			t.Errorf("%s:\n%s", what, sql)
		}
	}
	run(postgresImportScript)
	b, err := os.ReadFile(loaded)
	if err != nil {
		t.Fatal(err)
	}
	check("the import", string(b), "COMMIT;")

	_, dump, err := dbengine.Dump(dbengine.Postgres)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(run(dump)))
	if err != nil {
		t.Fatal(err)
	}
	b, err = io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	check("the dump", string(b), "SELECT 1;")
}

// What Heroku adds to each database stays there: its schema, the event triggers that call it, its roles. An
// event trigger of the app's own comes over, and rows that only look like one are rows.
func TestPostgresImportFromHeroku(t *testing.T) {
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("no awk")
	}
	const own = `CREATE EVENT TRIGGER mine ON ddl_command_end
         WHEN TAG IN ('CREATE TABLE')
   EXECUTE FUNCTION public.mine();
COMMENT ON EVENT TRIGGER mine IS 'kept';
`
	const rows = `COPY public.notes (id, body) FROM stdin;
CREATE EVENT TRIGGER x EXECUTE FUNCTION _heroku.y();
\.
`
	const theirs = `CREATE EVENT TRIGGER validate_extension ON ddl_command_end
         WHEN TAG IN ('CREATE EXTENSION')
   EXECUTE FUNCTION _heroku.validate_extension();
ALTER EVENT TRIGGER validate_extension ENABLE ALWAYS;
COMMENT ON EVENT TRIGGER validate_extension IS 'theirs';
`
	for _, heroku := range []bool{true, false} {
		dir := t.TempDir()
		asked := "exit 0"
		if heroku {
			asked = "echo 1"
		}
		for name, script := range map[string]string{
			"pg_dumpall": "echo 'CREATE ROLE somebody;'",
			"pg_dump":    "echo \"-- $*\"\ncat <<'SQL'\n" + rows + theirs + own + "SQL",
			"psql":       `case "$*" in *"nspname = '_heroku'"*) ` + asked + ` ;; *pg_policy*) echo 'CREATE ROLE u3abc;' ;; *-At*) ;; *) cat >"$LOADED" ;; esac`,
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("bash", "-c", postgresImportScript)
		loaded := filepath.Join(dir, "loaded.sql")
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "LOADED="+loaded, "SOURCE_URL=postgres://x/app",
			"POSTGRES_USER=app", "POSTGRES_PASSWORD=x", "POSTGRES_DB=app")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		b, err := os.ReadFile(loaded)
		if err != nil {
			t.Fatal(err)
		}
		sql := string(b)
		if !strings.Contains(sql, rows+own+"COMMIT;") && heroku || !strings.Contains(sql, rows+theirs+own+"COMMIT;") && !heroku {
			t.Errorf("heroku %v:\n%s", heroku, sql)
		}
		for _, of := range []string{"--exclude-schema=_heroku", "--no-owner --no-privileges"} {
			if strings.Contains(sql, of) != heroku {
				t.Errorf("heroku %v, and %s: %s", heroku, of, sql)
			}
		}
		if strings.Contains(sql, "CREATE ROLE somebody") == heroku || strings.Contains(sql, "CREATE ROLE u3abc") != heroku {
			t.Errorf("heroku %v, and its roles:\n%s", heroku, sql)
		}
	}
}
