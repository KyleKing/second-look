package lsp

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kyleking/second-look/internal/diag/project"
)

// The languageIds a didOpen carries for the built-in servers, which the
// protocol spells and a server matches on.
const (
	langJS = "javascript"
	langPy = "python"
	langTS = "typescript"
)

// Server is one language server and the files it answers for.
type Server struct {
	// Name is what the notes are attributed to, so a reader can tell a type
	// error from a lint rule without tracing either.
	Name string
	// Argv is the command, already carrying whatever puts it on stdio.
	Argv []string
	// Exts are the file extensions it is asked about, with their dots.
	Exts []string
	// Language is the languageId a didOpen carries, per extension. A server
	// that is told nothing about a file's language treats it as plain text.
	Language map[string]string
	// Roots are the files that mark the project a server is started in, most
	// telling first, and the names inside one group rank equally. A server
	// rooted above the project compiles the file under settings that are not
	// the project's and reports errors the change did not cause, and a server
	// rooted below a workspace loses the sibling packages that workspace joins.
	Roots [][]string
	// Needs are paths, relative to a candidate root, without which the server
	// cannot run there: tsserver resolves its own typescript out of the
	// workspace and exits where there is none. A directory holding a marker and
	// none of these is walked past rather than started in.
	Needs []string
	// Settings is what the server is configured with, in the shape that server
	// documents. A server reads it by being told once and by asking for a
	// section of it whenever it wants one, and both are answered from here.
	Settings map[string]any
	// Init is the initialize request's initializationOptions.
	Init map[string]any
	// SettingsFor is settings that depend on the root the server is started in,
	// merged under Settings where the two name the same key.
	SettingsFor func(checkout, root string) map[string]any
	// Ready is the preflight a server answers for the root it would start in,
	// nil where it has none to fail: tsserver execs a file the workspace's own
	// typescript has to ship, and finding out from the process is an error
	// nobody can read.
	Ready func(root string) error
}

// builtin are the servers second-look starts without being configured to.
//
// It is a short list on purpose: each one here is a server this project has
// actually been run against, and a server named on a guess would announce a
// capability that does not work. Everything else is named in the config, which
// is the same seam the dispatch command uses.
var builtin = []Server{
	{
		Name: "tsserver",
		Argv: []string{"typescript-language-server", "--stdio"},
		Exts: []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"},
		Language: map[string]string{
			".ts": langTS, ".mts": langTS, ".cts": langTS,
			".tsx": "typescriptreact", ".jsx": "javascriptreact",
			".js": langJS, ".mjs": langJS, ".cjs": langJS,
		},
		Roots: [][]string{{"tsconfig.json", "jsconfig.json"}, {"package.json"}},
		Needs: []string{filepath.Join("node_modules", "typescript")},
		Ready: tsReady,
		// Type acquisition runs npm install, and the syntax server is a second tsserver.
		Init: map[string]any{
			"disableAutomaticTypingAcquisition": true,
			"tsserver":                          map[string]any{"useSyntaxServer": "never"},
		},
	},
	{
		Name:     "gopls",
		Argv:     []string{"gopls"},
		Exts:     []string{".go"},
		Language: map[string]string{".go": "go"},
		Roots:    [][]string{{"go.work"}, {"go.mod"}},
	},
	{
		Name:        "pyright",
		Argv:        []string{"pyright-langserver", "--stdio"},
		Exts:        []string{".py", ".pyi"},
		Language:    map[string]string{".py": langPy, ".pyi": langPy},
		Roots:       [][]string{{"pyrightconfig.json"}, {"pyproject.toml", "setup.py", "setup.cfg"}},
		SettingsFor: pythonEnv,
	},
}

// Builtin is the default server list, which a config adds to or overrides by
// extension.
func Builtin() []Server { return append([]Server(nil), builtin...) }

// languageID is what a didOpen calls the file. An extension the server was
// listed for and has no name for is sent under the server's own name, which is
// what a single-language server expects anyway.
func (s Server) languageID(path string) string {
	if id, ok := s.Language[strings.ToLower(filepath.Ext(path))]; ok {
		return id
	}

	return s.Name
}

// rootFor is the directory a server is started in for one file.
func (s Server) rootFor(checkout, path string) string {
	return project.Root(checkout, path, s.Roots, s.Needs)
}

// pick is the server for a path, and false where no configured server claims
// its extension or the one that does is not installed.
func pick(servers []Server, path string) (Server, bool) {
	ext := strings.ToLower(filepath.Ext(path))

	for i := range servers {
		s := &servers[i]
		if len(s.Argv) == 0 {
			continue
		}

		for _, e := range s.Exts {
			if !strings.EqualFold(e, ext) {
				continue
			}

			if _, err := exec.LookPath(s.Argv[0]); err != nil {
				return Server{}, false
			}

			return *s, true
		}
	}

	return Server{}, false
}

// Answers reports whether any of these servers is installed and claims one of
// these paths, which is what decides whether a review offers the pass at all.
func Answers(servers []Server, paths []string) bool {
	for _, p := range paths {
		if _, ok := pick(servers, p); ok {
			return true
		}
	}

	return false
}

// errNoTSServer is what a TypeScript 6 workspace answers with: it ships no
// lib/tsserver.js for typescript-language-server to exec.
var errNoTSServer = errors.New("the workspace's typescript has no lib/tsserver.js: " +
	"TypeScript 6 removed it")

// tsReady refuses a root whose own typescript cannot serve, so starting
// typescript-language-server there only dies after the handshake. A root with
// no typescript at all passes, since the server then falls back to its own.
func tsReady(root string) error {
	ts := filepath.Join(root, "node_modules", "typescript")
	if _, err := os.Stat(ts); os.IsNotExist(err) {
		return nil
	}

	if _, err := os.Stat(filepath.Join(ts, "lib", "tsserver.js")); err != nil {
		return errNoTSServer
	}

	return nil
}

// pythonEnv is the interpreter a project keeps beside itself, which a pyright
// told nothing answers for with whatever Python is on the PATH.
func pythonEnv(checkout, root string) map[string]any {
	bins := []string{filepath.Join(".venv", "bin"), filepath.Join("venv", "bin")}

	if at := project.Tool(checkout, root, langPy, bins); at != langPy {
		return map[string]any{langPy: map[string]any{"pythonPath": at}}
	}

	return nil
}

// mergeSettings answers one settings map: the per-root values as the floor
// and the configured ones over them, so a key somebody set beats a detected one.
func mergeSettings(base, over map[string]any) map[string]any {
	if len(over) == 0 {
		return base
	}

	out := make(map[string]any, len(base)+len(over))

	for k, v := range base {
		out[k] = v
	}

	for k, v := range over {
		if b, isMap := out[k].(map[string]any); isMap {
			if o, ok := v.(map[string]any); ok {
				out[k] = mergeSettings(b, o)

				continue
			}
		}

		out[k] = v
	}

	return out
}
