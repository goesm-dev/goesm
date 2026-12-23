package test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/goesm-dev/goesm/internal/build"
)

// The use cases goesm supports (docs/use-cases.md), as programs under
// testdata/usecases compared with native Go: command-line tools, a build
// tool, server-side rendering, an HTTP and Connect backend served with
// http.ListenAndServe under Node.js and Bun and as a fetch handler under
// Cloudflare Workers (workerd), the Connect client, and popular libraries.

// nativeBin builds a command of testdata/usecases natively.
func nativeBin(t *testing.T, pkg string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), filepath.Base(pkg))
	build := exec.Command("go", "build", "-o", bin, pkg)
	build.Dir = testdata("usecases")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, out)
	}
	return bin
}

func runtimesUnderTest(t *testing.T) []string {
	rts := []string{"node"}
	if hasBun(t) {
		rts = append(rts, "bun")
	}
	return rts
}

// runWith runs name with args, standard input and extra environment.
func runWith(t *testing.T, stdin string, env []string, name string, args ...string) programResult {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	timer := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
	err := cmd.Run()
	timer.Stop()
	r := programResult{stdout: stdout.String(), stderr: stderr.String()}
	if exit, ok := err.(*exec.ExitError); ok {
		r.code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return r
}

// TestUseCaseCLI runs command-line tools with arguments, standard input,
// environment variables and files: one on the standard library alone (flag,
// os, path/filepath, encoding/csv, text/template, log/slog, ...) and one on
// spf13/cobra.
func TestUseCaseCLI(t *testing.T) {
	requireNode(t)
	dir := testdata("usecases")
	cases := []struct {
		pkg   string
		runs  [][]string
		stdin string
	}{
		{"./cli", [][]string{{"-v", "-name", "x", "-n", "5", "-d", "2m", "rest1", "rest2"}, {"-n", "bad"}, {}}, "a b c\nd e\n"},
		{"./cobra", [][]string{{"greet", "-u", "-n", "2", "a", "b"}, {"--help"}, {"greet", "--help"}, {"greet"}, {"fail"}, {"nope"}, {"completion", "bash"}}, ""},
	}
	env := []string{"UC_ENV=yes"}
	for _, c := range cases {
		t.Run(filepath.Base(c.pkg), func(t *testing.T) {
			bin := nativeBin(t, c.pkg)
			js := buildPkg(t, dir, c.pkg)
			for _, args := range c.runs {
				// Usage messages name the executable.
				want := runWith(t, c.stdin, env, bin, args...)
				want.stdout = strings.ReplaceAll(want.stdout, bin, "prog")
				want.stderr = strings.ReplaceAll(want.stderr, bin, "prog")
				for _, rt := range runtimesUnderTest(t) {
					got := runWith(t, c.stdin, env, rt, append([]string{js}, args...)...)
					got.stdout = strings.ReplaceAll(got.stdout, js, "prog")
					got.stderr = strings.ReplaceAll(got.stderr, js, "prog")
					if got != want {
						t.Errorf("%s %v:\n--- goesm\n%+v\n--- native Go\n%+v", rt, args, got, want)
					}
				}
			}
		})
	}
}

// TestUseCaseBuildTool runs a static site generator (goldmark, yaml.v3,
// BurntSushi/toml, gzip, sha256) that reads a directory and writes another,
// and server-side rendering with html/template and embed.
func TestUseCaseBuildTool(t *testing.T) {
	requireNode(t)
	dir := testdata("usecases")
	t.Run("site", func(t *testing.T) {
		bin := nativeBin(t, "./site")
		js := buildPkg(t, dir, "./site")
		wantDir := t.TempDir()
		want := runWith(t, "", nil, bin, filepath.Join(dir, "site"), wantDir)
		wantManifest, _ := os.ReadFile(filepath.Join(wantDir, "manifest.json"))
		if want.code != 0 || len(wantManifest) == 0 {
			t.Fatalf("native run: %+v", want)
		}
		for _, rt := range runtimesUnderTest(t) {
			gotDir := t.TempDir()
			got := runWith(t, "", nil, rt, js, filepath.Join(dir, "site"), gotDir)
			if got != want {
				t.Errorf("%s:\n--- goesm\n%+v\n--- native Go\n%+v", rt, got, want)
			}
			for _, f := range []string{"manifest.json", "index.html", "guide.html"} {
				w, _ := os.ReadFile(filepath.Join(wantDir, f))
				g, err := os.ReadFile(filepath.Join(gotDir, f))
				if err != nil || string(g) != string(w) {
					t.Errorf("%s: %s differs (%v)", rt, f, err)
				}
			}
		}
	})
	t.Run("ssr", func(t *testing.T) {
		want := runWith(t, "", nil, nativeBin(t, "./ssr/cmd"))
		js := buildPkg(t, dir, "./ssr/cmd")
		for _, rt := range runtimesUnderTest(t) {
			if got := runWith(t, "", nil, rt, js); got != want {
				t.Errorf("%s:\n--- goesm\n%+v\n--- native Go\n%+v", rt, got, want)
			}
		}
	})
}

// TestUseCaseLibraries runs programs that exercise popular pure-Go
// libraries (testdata/usecases/libs), which also work when imported from
// TypeScript.
func TestUseCaseLibraries(t *testing.T) {
	requireNode(t)
	dir := testdata("usecases")
	libs, _ := filepath.Glob(filepath.Join(dir, "libs", "*", "main.go"))
	if len(libs) == 0 {
		t.Fatal("no library programs found")
	}
	for _, m := range libs {
		name := filepath.Base(filepath.Dir(m))
		t.Run(name, func(t *testing.T) {
			pkg := "./libs/" + name
			want := runWith(t, "", nil, nativeBin(t, pkg))
			js := buildPkg(t, dir, pkg)
			for _, rt := range runtimesUnderTest(t) {
				if got := runWith(t, "", nil, rt, js); got != want {
					t.Errorf("%s:\n--- goesm\n%+v\n--- native Go\n%+v", rt, got, want)
				}
			}
		})
	}
}

// TestUseCaseProtoRuntime checks that proto and protojson encode and decode
// the usual messages in the runtime (runtime/src/protowire.ts and
// protojson.ts), without protobuf's own code, which gives the same results
// many times slower.
func TestUseCaseProtoRuntime(t *testing.T) {
	requireNode(t)
	t.Run("wire", func(t *testing.T) {
		testProtoOriginals(t, "protowirekinds", "goesmMarshalWireOriginal", "goesmUnmarshalWireOriginal")
	})
	t.Run("json", func(t *testing.T) {
		testProtoOriginals(t, "protojsonkinds", "goesmMarshalOriginal", "goesmUnmarshalOriginal")
	})
}

// testProtoOriginals checks that a program calls the original functions for
// its random messages, but not for the plain ones.
func testProtoOriginals(t *testing.T, program string, originals ...string) {
	js := buildPkg(t, testdata("usecases"), "./libs/"+program)
	// calls returns how often a run with env calls the original functions.
	calls := func(env ...string) map[string]int {
		dir := t.TempDir()
		if r := runWith(t, "", append(env, "NODE_V8_COVERAGE="+dir), "node", js); r.code != 0 {
			t.Fatalf("%+v", r)
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		if len(files) == 0 {
			t.Fatal("node wrote no coverage")
		}
		n := map[string]int{}
		for _, file := range files {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var cov struct {
				Result []struct {
					Functions []struct {
						FunctionName string
						Ranges       []struct{ Count int }
					}
				}
			}
			if err := json.Unmarshal(b, &cov); err != nil {
				t.Fatal(err)
			}
			for _, r := range cov.Result {
				for _, f := range r.Functions {
					for _, o := range originals {
						if strings.HasSuffix(f.FunctionName, o) {
							n[o] += f.Ranges[0].Count
						}
					}
				}
			}
		}
		return n
	}
	for name, n := range calls("PLAIN=1") {
		if n != 0 {
			t.Errorf("plain messages called %s %d times", name, n)
		}
	}
	all := calls("COUNT=1")
	for _, o := range originals {
		if all[o] == 0 {
			t.Errorf("no message called %s", o)
		}
	}
}

// freePort returns a TCP port on 127.0.0.1 that nothing listens on.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// server is a running server process.
type server struct {
	cmd    *exec.Cmd
	url    string
	stdout *strings.Builder
}

// startServer starts name args with PORT set and waits until the port
// accepts connections.
func startServer(t *testing.T, env []string, name string, args ...string) *server {
	t.Helper()
	port := freePort(t)
	cmd := exec.Command(name, args...)
	cmd.Env = append(append(os.Environ(), env...), fmt.Sprintf("PORT=%d", port))
	out := &strings.Builder{}
	cmd.Stdout = out
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s %v does not listen on %s", name, args, addr)
		}
	}
	return &server{cmd: cmd, url: "http://" + addr, stdout: out}
}

// stop shuts the server down with SIGINT and returns its standard output.
func (s *server) stop(t *testing.T) string {
	t.Helper()
	s.cmd.Process.Signal(syscall.SIGINT)
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("server exited with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Errorf("server did not stop after SIGINT")
		s.cmd.Process.Kill()
		<-done
	}
	return s.stdout.String()
}

// TestUseCaseServer serves package edge's Handler (a REST API and a Connect
// service) with http.ListenAndServe under Node.js and Bun, and compares what
// the client gets with a native server; the client also runs as goesm
// against the native server (the Connect client over fetch).
func TestUseCaseServer(t *testing.T) {
	requireNode(t)
	dir := testdata("usecases")
	env := []string{"GREETING=hello from the environment"}
	nativeServer := nativeBin(t, "./server")
	nativeClient := nativeBin(t, "./client")
	jsServer := buildPkg(t, dir, "./server")
	jsClient := buildPkg(t, dir, "./client")

	// The API keeps state, so every client gets a server of its own.
	upstream := startServer(t, env, nativeServer)
	proxied := upstream.url + "/hello/proxied"
	ref := startServer(t, env, nativeServer)
	want := runWith(t, "", nil, nativeClient, ref.url, proxied)
	if want.code != 0 || !strings.Contains(want.stdout, "grpcweb count end: <nil>") {
		t.Fatalf("native client against the native server: %+v", want)
	}
	wantLog := ref.stop(t)
	ref = startServer(t, env, nativeServer)
	if got := runWith(t, "", nil, "node", jsClient, ref.url, proxied); got != want {
		t.Errorf("goesm client against the native server:\n--- goesm\n%s\n--- native Go\n%s", got.stdout+got.stderr, want.stdout)
	}
	for _, rt := range runtimesUnderTest(t) {
		t.Run(rt, func(t *testing.T) {
			srv := startServer(t, env, rt, jsServer)
			if got := runWith(t, "", nil, nativeClient, srv.url, proxied); got != want {
				t.Errorf("native client against the goesm server:\n--- goesm\n%s\n--- native Go\n%s", got.stdout+got.stderr, want.stdout)
			}
			if got := srv.stop(t); got != wantLog {
				t.Errorf("server output:\n--- goesm\n%s\n--- native Go\n%s", got, wantLog)
			}
		})
	}
}

// TestUseCaseEdge serves package edge's Handler as the fetch handler of a
// Cloudflare Worker, `export default { fetch: Handler() }` (an http.Handler
// result is a fetch handler),
// in workerd (installed by npm ci in test/), and compares what the client
// gets with a native server. GREETING is a text binding, which reaches
// os.Getenv through nodejs_compat's process.env.
func TestUseCaseEdge(t *testing.T) {
	requireNode(t)
	workerd, _ := filepath.Abs(filepath.Join("node_modules", ".bin", "workerd"))
	if _, err := os.Stat(workerd); err != nil {
		if os.Getenv("GOESM_REQUIRE_TOOLS") != "" {
			t.Fatalf("workerd is not installed: run npm ci in test/")
		}
		t.Skip("workerd is not installed (run npm ci in test/)")
	}
	dir := testdata("usecases")
	const greeting = "hello from the environment"
	nativeServer := nativeBin(t, "./server")
	upstream := startServer(t, nil, nativeServer)
	proxied := upstream.url + "/hello/proxied"
	ref := startServer(t, []string{"GREETING=" + greeting}, nativeServer)
	nativeClient := nativeBin(t, "./client")
	want := runWith(t, "", nil, nativeClient, ref.url, proxied)

	bundle := buildPkg(t, dir, "./edge")
	work := filepath.Dir(bundle)
	worker := `import { Handler } from "./` + filepath.Base(bundle) + `";
export default { fetch: Handler() };
`
	if err := os.WriteFile(filepath.Join(work, "worker.js"), []byte(worker), 0o644); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	config := fmt.Sprintf(`using Workerd = import "/workerd/workerd.capnp";
const config :Workerd.Config = (
  services = [
    (name = "main", worker = .worker),
    (name = "internet", network = (allow = ["public", "private", "local"])),
  ],
  sockets = [(name = "http", address = "127.0.0.1:%d", http = (), service = "main")],
);
const worker :Workerd.Worker = (
  modules = [
    (name = "worker.js", esModule = embed "worker.js"),
    (name = %q, esModule = embed %q),
  ],
  compatibilityDate = "2025-09-01",
  compatibilityFlags = ["nodejs_compat"],
  bindings = [(name = "GREETING", text = %q)],
  globalOutbound = "internet",
);
`, port, filepath.Base(bundle), filepath.Base(bundle), greeting)
	if err := os.WriteFile(filepath.Join(work, "config.capnp"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(workerd, "serve", "config.capnp")
	cmd.Dir = work
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	logs := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			select {
			case logs <- sc.Text():
			default:
			}
		}
	}()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("workerd does not listen on %s", addr)
		}
	}
	if got := runWith(t, "", nil, nativeClient, "http://"+addr, proxied); got != want {
		t.Errorf("native client against the Worker:\n--- goesm\n%s\n--- native Go\n%s", got.stdout+got.stderr, want.stdout)
		for len(logs) > 0 {
			t.Log("workerd:", <-logs)
		}
	}
}

// TestUseCaseWorker serves Connect requests with the smallest Connect
// backend for Workers, one service behind net/http as a fetch handler, and
// bounds its minified bundle: 4.5 MB when every package of the module was
// reachable (with the service's client, net/http's client and TLS),
// package initializers kept TLS, X.509 and elliptic curves, and an io.Pipe
// of that client code made fmt async; 1.87 MB when the code serving a fetch
// could store a *http.Server in a context, whose type descriptor kept TLS
// and X.509; 1.44 MB with the protobuf runtime for messages and kinds of
// fields that the service does not have.
func TestUseCaseWorker(t *testing.T) {
	requireNode(t)
	const max = 1_270_000
	out := t.TempDir()
	res, err := build.Build(build.Options{Dir: testdata("usecases"), Patterns: []string{"./worker"}, OutDir: out, Minify: true})
	if err != nil {
		t.Fatal(err)
	}
	bundle := ""
	for _, o := range res.Outputs {
		if filepath.Ext(o) == ".js" {
			bundle = o
		}
	}
	fi, err := os.Stat(bundle)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("./worker: %d bytes", fi.Size())
	if fi.Size() > max {
		t.Errorf("./worker: bundle is %d bytes, more than %d", fi.Size(), max)
	}
	// A unary call, its error, and a server stream, in Connect's JSON
	// encoding (protojson's whitespace varies by design).
	const script = `
const { Handler } = await import(process.argv[1]);
const fetch = Handler();
const url = "http://worker.test/greet.v1.GreetService/";
const norm = (s) => JSON.stringify(JSON.parse(s));
const out = [];
for (const name of ["Ada", ""]) {
  const res = await fetch(new Request(url + "Greet", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ name, nums: [1, 2, 3] }) }));
  out.push(res.status + " " + norm(await res.text()));
}
const msg = new TextEncoder().encode(JSON.stringify({ name: "Bo", nums: [4, 5] }));
const env = new Uint8Array(5 + msg.length);
new DataView(env.buffer).setUint32(1, msg.length);
env.set(msg, 5);
const res = await fetch(new Request(url + "Count", { method: "POST", headers: { "content-type": "application/connect+json" }, body: env }));
const b = new Uint8Array(await res.arrayBuffer());
for (let i = 0; i < b.length; ) {
  const n = new DataView(b.buffer, b.byteOffset + i + 1, 4).getUint32(0);
  out.push(b[i] + " " + norm(new TextDecoder().decode(b.subarray(i + 5, i + 5 + n))));
  i += 5 + n;
}
console.log(out.join("\n"));
`
	got := string(runNode(t, "--input-type=module", "-e", script, bundle))
	want := `200 {"greeting":"Hello, Ada!","sum":"6"}
400 {"code":"invalid_argument","message":"name is required"}
0 {"greeting":"Bo"}
0 {"greeting":"Bo","sum":"5"}
2 {}
`
	if got != want {
		t.Errorf("Connect calls:\n--- goesm\n%s--- want\n%s", got, want)
	}
}

// TestUseCaseWebClient calls package edge's Connect service with the client
// a web page has for it (testdata/usecases/webclient), and bounds the
// client's minified bundle: 2.10 MB when protobuf's calls of a message's
// methods through reflection kept DefaultTransport's Proxy, which only
// reflection could then call, with the tables of internationalized domain
// names, 1.72 MB with the methods of math/big and encoding/asn1 (see
// TestBundleSize's httpget), 1.60 MB with package unicode's tables of
// letters, marks, numbers, punctuation, symbols and cases, 1.56 MB with
// GODEBUG's bisect matcher and os.File, 1.51 MB with the protobuf runtime
// for messages and kinds of fields that the service does not have, and 1.29
// MB with json v2's encoder for json.Compact.
func TestUseCaseWebClient(t *testing.T) {
	requireNode(t)
	const max = 1_260_000
	res, err := build.Build(build.Options{Dir: testdata("usecases"), Patterns: []string{"./webclient"}, OutDir: t.TempDir(), Minify: true})
	if err != nil {
		t.Fatal(err)
	}
	bundle := ""
	for _, o := range res.Outputs {
		if filepath.Ext(o) == ".js" {
			bundle = o
		}
	}
	fi, err := os.Stat(bundle)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("./webclient: %d bytes", fi.Size())
	if fi.Size() > max {
		t.Errorf("./webclient: bundle is %d bytes, more than %d", fi.Size(), max)
	}
	srv := startServer(t, nil, nativeBin(t, "./server"))
	const script = `
const { Greet } = await import(process.argv[1]);
console.log(await Greet(process.argv[2], "Ada"));
console.log(await Greet(process.argv[2], "").catch((err) => err.message));
`
	got := string(runNode(t, "--input-type=module", "-e", script, bundle, srv.url))
	if want := "Hello, Ada! tags=0 hdr=\ninvalid_argument: name is required\n"; got != want {
		t.Errorf("Connect calls:\n--- goesm\n%s--- want\n%s", got, want)
	}
}
