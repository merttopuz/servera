package words

import (
	"regexp"
	"strings"
	"testing"
)

func TestWhy(t *testing.T) {
	for raw, want := range map[string]string{
		"the start command uses ${{NOPE}}, which is not a variable of this service: add one under Variables and write ${{NAME}}": "The start command cannot run. The start command uses ${{NOPE}}, which is not a variable of this service: add one under Variables and write ${{NAME}}.",
		"exited with code 0":   "It stopped by itself. It ended without an error, so it was not started again.",
		"exited with code 143": "It stopped by itself. Exit code 143.",
		"exited with code 1; it last printed: Error: relation orders_daily does not exist": "Error: relation orders_daily does not exist.",
		"the server's disk is full. Make room on it, then deploy again":                    "The server's disk is full. Make room on it, then deploy again.",
		"railpack could not determine how to build this app; add a Dockerfile":             "Servera cannot tell how to build this app. Add a Dockerfile to it, or set its build and start commands.",
		"pull image: pull traefik/whoami:no-such-tag: Error response from daemon: failed to resolve reference \"docker.io/traefik/whoami:no-such-tag\": docker.io/traefik/whoami:no-such-tag: not found": "There is no whoami:no-such-tag.",
		"pull image: pull ghcr.io/a/b:1: toomanyrequests: slow down":                                   "ghcr.io lets no more be pulled for now. Wait a while, or give it an account.",
		"server offline: the node holding this service's volume is offline":                            "The server its volume is on does not answer.",
		"server offline: the server holding this service's volume is offline":                          "The server its volume is on does not answer.",
		"server offline: no schedulable node is online to run this deployment":                         "No server could take it. None that takes new work is online.",
		"the header X-Key is empty once its variables are filled in":                                   "The request cannot be sent. The header X-Key is empty once its variables are filled in.",
		"the request uses ${{KEY}} in its URL, which is no http:// or https:// address once filled in": "The request cannot be sent. The request uses ${{KEY}} in its URL, which is no http:// or https:// address once filled in.",
		"node is offline":       "Its server does not answer.",
		"the server is offline": "Its server does not answer.",
		"the server holding the backup is offline, and no copy of it is kept elsewhere":                                                                            "The server the backup is on does not answer. There is no copy elsewhere.",
		"server offline: no server can take it":                                                                                                                    "No server could take it. No server can take it.",
		"deployment failed: container exited with code 64; it last printed: no entry file: add index.ts":                                                           "No entry file: add index.ts.",
		"deployment failed: the container could not start: unable to find user app: no matching entries in passwd file":                                            "The container could not start. Unable to find user app: no matching entries in passwd file.",
		"deployment failed: the container crashed 3 times while starting; check the deploy logs":                                                                   "It keeps stopping while it starts. 3 times in a row.",
		"deployment failed: the container crashed 3 times while starting; it last printed: Killed":                                                                 "Killed.",
		"deployment failed: container exited with code 0":                                                                                                          "It finished at once. Nothing in it keeps running.",
		"deployment failed: the container crashed 3 times while starting; it last printed: [FATAL tini (7)] exec /bin/sh failed: No such file or directory":        "This image has no shell, so it cannot run a start command.",
		`deployment failed: the container could not start: exec: "sh": executable file not found in $PATH`:                                                         "This image has no shell, so it cannot run a start command.",
		"deployment failed: not healthy before timeout: port 8080 is not accepting connections; it listens on 9000":                                                "Nothing answers on port 8080. It listens on 9000.",
		"deployment failed: not healthy before timeout: port 8080 is not accepting connections":                                                                    "Nothing answers on port 8080.",
		"deployment failed: not healthy before timeout: port 80 is not accepting connections; it last printed: Listening on :8080":                                 "Nothing answers on port 80.",
		"pull image: the registry refused the saved credentials for ghcr.io/acme/api:3, or they cannot read it: check them under Settings → Sources (denied)":      "ghcr.io refused the saved password.",
		`deployment failed: not healthy before timeout: health check /: Get "http://srv-web-01a2-0:3000/": dial tcp 10.129.21.9:3000: connect: connection refused`: "Nothing answers on port 3000.",
		"deployment failed: not healthy before timeout: health check /up: dial tcp: connect: connection refused":                                                   "Nothing answered at /up. Nothing listens on its port.",
		"deployment failed: not healthy before timeout: health check /up returned 500":                                                                             "It never passed its health check. /up answered 500.",
		`build failed: failed to solve: process "/bin/sh -c npm run build" did not complete successfully: exit code: 1`:                                            "The build failed. “npm run build” ended with exit code 1.",
		`build failed: failed to solve: ResourceExhausted: process "/bin/sh -c turbo build" did not complete successfully: cannot allocate memory`:                 "The build failed. “turbo build” was killed, usually for lack of memory.",
		"cannot access https://github.com/shop/web.git: the repository is private or does not exist. Give it access":                                               "The repository cannot be read. shop/web is private or does not exist.",
		"deployment failed: container was killed: out of memory":                                                                                                   "It ran out of memory.",
		"Error response from daemon: No such container: srv-postgres-01a25b78aae0701aa8db926a541bb25e-0":                                                           "It was not running on its server.",
		"Error response from daemon: container 5f96f0e5d791 is not running":                                                                                        "It was not running on its server.",
		"Error response from daemon: Container srv-postgres-0 is paused, unpause the container before exec":                                                        "It was paused on its server.",
		"dump exited with code 137: mysqldump: Got error: 2026: SSL connection error: error:0 when trying to connect":                                              "The database did not take the connection.",
		`dump exited with code 1: pg_dump: error: connection to server at "127.0.0.1", port 5432 failed: FATAL:  role "root" does not exist`:                       `pg_dump: error: connection to server at "127.0.0.1", port 5432 failed: FATAL:  role "root" does not exist.`,
		"dump exited with code 1: ": "The database could not be read. Exit code 1.",
		"dump exited with code 1:":  "The database could not be read. Exit code 1.",
		"fetch backup: open /var/lib/servera/backups/a/b.dump: no such file or directory":        "The backup is not on its server any more.",
		"the node holding the backup is offline and there is no off-site copy":                   "The server the backup is on does not answer. There is no copy elsewhere.",
		"failed to write JSON message: failed to marshal JSON: failed to write msg: broken pipe": "The connection to its server broke off.",
		"the agent restarted": "The connection to its server broke off.",
		"Error response from daemon: failed to set up container networking: network servera-env not found": "Failed to set up container networking: network servera-env not found.",
		"mysql:8.4 runs MySQL 8.4.13, but the data was last opened by MySQL 9.7.4. The database stays":     "mysql:8.4 runs MySQL 8.4.13, but the data was last opened by MySQL 9.7.4.",
		"Not switched: /checkout answers 500 on the new version. Visitors still have the version before.":  "Held back. /checkout answers 500 on the new version.",
		"": "",
	} {
		if got := Why(raw).String(); got != want {
			t.Errorf("%s\n  got  %s\n  want %s", raw, got, want)
		}
	}
}

// A deployment's page names a failure in the same words: every heading there is one of these here.
func TestTheDashboardNamesFailuresTheSame(t *testing.T) {
	here := read(t, "internal/words/failure.go")
	page := read(t, "web/src/features/service/deployment.ts")
	heading := regexp.MustCompile("=> \\(\\{ title: (?:'([^']+)'|\"([^\"]+)\"|`([^`]+)`)")
	seen := 0
	for _, m := range heading.FindAllStringSubmatch(page, -1) {
		seen++
		for _, part := range regexp.MustCompile(`\$\{[^}]+\}`).Split(m[1]+m[2]+m[3], -1) {
			if !strings.Contains(here, strings.TrimSpace(part)) {
				t.Errorf("the page says %q, internal/words/failure.go has no %q", m[1]+m[2]+m[3], part)
			}
		}
	}
	if seen < 30 {
		t.Errorf("only %d headings found in deployment.ts: has it changed its shape?", seen)
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "",
		"dump exited with code 137: ":         "It ran out of memory.",
		"container was killed: out of memory": "It ran out of memory.",
		"fetch backup: open /var/lib/servera/backups/a.dump: no such file or directory": "The backup is not on its server any more.",
		"node is offline": "Its server does not answer.",
		"no node online":  "No server is online for it.",
		"no server is online: no schedulable node is online to run this deployment": "No server is online for it.",
		"no other schedulable node is online":                                       "No server is online for it.",
		"no space left on device":                                                   "The disk is full.",
		"the backup's file is not on this server":                                   "The backup's file is not there.",
		"open Dockerfile: no such file or directory":                                "", // not every file is a backup's
		"api:7 is not on this server: Servera's own":                                "",
		"checksum mismatch: sent 1f, received 2e":                                   "",
		"Error response from daemon: OCI runtime failed":                            "",
		"dump exited with code 1: pg_dump: error":                                   "The database could not be read.",
		"container exited with code 1":                                              "It stopped by itself.",
		"the build failed. See its logs.":                                           "The build failed.",
		"there is no successful backup to restore":                                  "There is no successful backup to restore.",
	} {
		if got := Plain(in); got != want {
			t.Errorf("Plain(%q) = %q, want %q", in, got, want)
		}
	}
}
