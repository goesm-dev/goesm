# Changelog

[日本語](CHANGELOG.ja.md)

The changes in each goesm version, newest first. Every tagged version is a semver prerelease, so `go install github.com/goesm-dev/goesm/cmd/goesm@latest` picks the newest one. The notes of each GitHub release are its section here and in [CHANGELOG.ja.md](CHANGELOG.ja.md); [docs/releasing.md](docs/releasing.md) explains how.

## Unreleased

Changes on `main` since v0.0.1-beta.9: [v0.0.1-beta.9...main](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.9...main).

### Bundle size

- `json.Compact`, `json.Indent` and `json.MarshalIndent` format with the small scanner of encoding/json's own implementation, not with json v2's encoder, which brought all of `encoding/json/jsontext`: a program that only formats JSON goes from 228 to 49 KB minified (62.6 to 16.1 KB gzipped, `TestBundleSize/jsonindent`), and formats 1.2 to 2.5 times as fast. connect-go's client compacts the JSON of idempotent requests, so a client of one Connect service goes from 1.29 to 1.21 MB (330 to 311 KB, `TestUseCaseWebClient`).
- A program with protobuf messages carries only what its messages use of the protobuf runtime. A client of one Connect service goes from 1.51 to 1.29 MB minified (365 to 330 KB gzipped, `TestUseCaseWebClient`), a Worker with one Connect service from 1.44 to 1.21 MB (349 to 314 KB, `TestUseCaseWorker`), and a program that decodes and encodes messages from 780 to 542 KB (173 to 133 KB, `compare/protomsg`). The runtime tells by reflection what kind of message it has, so each program had the code for messages of the first protobuf API with the derivation of their descriptors, for the opaque API, for fields that are decoded lazily, for extensions, for messages of other implementations such as `dynamicpb`, and for all 18 kinds of fields, each alone, optional, in lists, in maps and in extensions. goesm looks for these in the types and struct tags of the program and leaves out what it does not have (`internal/lower/protouse.go`).
- A program no longer keeps `os.File`, with `internal/poll`, the files of `syscall` and the texts of their errors, to write to standard error: `http.Get` goes from 408 to 372 KB minified (117.0 to 106.9 KB gzipped, `TestBundleSize/httpget`), a client of one Connect service from 1.54 to 1.50 MB (370 to 357 KB), and a package that logs with `log.Printf` and `fmt.Fprintf(os.Stderr, ...)` from 162 to 119 KB (48.6 to 35.9 KB, `TestBundleSize/logs`).
  - The standard logger of package `log` writes to the host's standard error directly, as `fmt.Println` does to standard output. `log.Writer()` still returns `os.Stderr`. `net/http` logs with it.
  - `fmt.Fprint`, `Fprintln` and `Fprintf` to `os.Stdout` or `os.Stderr` are lowered as `Print`, `Println` and `Printf` are. They were meant to be since v0.0.1-beta.8, but the lowering compared the wrong name and left them as they were.
  - protobuf's `internal/detrand` does not read the program's file under Node.js and Bun to vary the output of `protojson` and `prototext` with its hash. The output is the one that browsers and Workers, which have no such file, always got.
- `internal/godebug` is a package of goesm's own that reads a setting from the text of `GODEBUG`. The standard library's keeps a cache for a runtime that changes the settings, the table of all settings and `internal/bisect`, which matches call stacks that goesm does not have: 16 KB minified (4.7 KB gzipped) of every program that parses a URL or a cookie. `http.Get` goes from 425 to 408 KB (121.8 to 117.0 KB gzipped, `TestBundleSize/httpget`), a client of one Connect service from 1.56 to 1.54 MB (375 to 370 KB). A setting restricted to some call stacks, `name=value#pattern`, is off.
- `unicode.IsLetter`, `IsUpper`, `IsLower`, `IsMark`, `IsNumber`, `IsPunct`, `IsSymbol`, `IsPrint` and `IsGraphic` ask the engine's character classes (`\p{L}`) instead of Go's tables, and `SimpleFold` and `ToTitle` its case mapping instead of `CaseRanges`. A client of one Connect service goes from 1.60 to 1.56 MB minified (389 to 375 KB gzipped), a package that splits words and compares them with `strings.EqualFold` from 71 to 26 KB (23.5 to 9.6 KB, `TestBundleSize/words`), and a pattern for Go's regexp engines from 148 to 137 KB (`regexgo`). The engine classifies 256 runes at a time when the first of them is asked for: over Japanese text, `IsLetter` takes an eighth of the time on Node.js and a sixth on Bun, `ToLower` a third and a seventh. Results equal native Go's for every code point where the engine has Go's version of Unicode, as Node.js 26 and Bun 1.4 do; a character newer than the engine's Unicode is in no category.
- `goesm emit-ts -parts dir` also writes the modules divided between the packages named on the command line (`internal/parts`), for apps whose pages are entries of one program. A bundler puts a module in one chunk, and goesm writes one module per Go package, so each page loaded all that the other pages use of the packages they share, the standard library's too. In the tree of `-parts`, what the same pages use of a package is a module of its own. In an app of three pages that share one package, the page that adds up prices loads 189 KB of minified JavaScript (58 KB gzipped) instead of 365 KB (107 KB), and the pages that search and sum up orders, which use nearly all of the program, 1 % more (3 % gzipped) for one more chunk.
- Reflection no longer keeps the methods of values that cannot get to it: `http.Get` goes from 564 to 425 KB minified (160 to 122 KB gzipped, `TestBundleSize/httpget`), without `big.Int`'s and X.509's formatting, a client of one Connect service from 1.72 to 1.60 MB (424 to 390 KB, `TestUseCaseWebClient`), and a package rendering an `html/template` from 866 to 723 KB (240 to 202 KB, `testdata/usecases/ssr`). fmt and encoding/json call the methods of what they find inside a value, and every type stored in any interface value counted as one that they may come across.
  - They take their values as an `any`, as `reflect.ValueOf` does. So reflection now reaches the types converted to `any`, or to an interface type whose values are converted or asserted to `any`, directly or by way of other interface types, and what their values hold (`internal/lower/storedflow.go`). `net/http` keeps its `*Transport` in a `RoundTripper`, which nothing converts to `any`: fmt cannot come across the certificates of its TLS configuration.
  - A generic function stores in interface values what it converts for the type arguments that reachable code calls it with. Every type argument counted as such a type, also in the declarations of variables and types that nothing uses.
  - An argument that a constant format prints with `%T`, and `x` in `reflect.TypeOf(x).String()`, give their type and not their value.
- A client of one Connect service goes from 2.10 to 1.72 MB minified (515 to 424 KB gzipped, `TestUseCaseWebClient`). It kept `ProxyFromEnvironment`, which `http.DefaultTransport` has in its `Proxy` field, with the tables of internationalized domain names, though its requests go through `fetch`: protobuf calls methods of old generated messages with `reflect.Value.Call`, and in a program with such a call reflection can read any function field and call it. A call of what is always a method that reflection looked up, `v.MethodByName("M").Call(nil)` or a call of the `Func` of a `reflect.Method`, whose arguments are not read by reflection either, no longer counts as one that can.
- A function of the standard library that only reflection reads from a struct field is kept when reflection stores it in a field of the program that the program calls, as `reflect.ValueOf(&hooks).Elem().Field(0).Set(v.FieldByName("Proxy"))` does with `http.DefaultTransport`'s. The program panicked with "was left out as never called". Such a function now counts as called wherever reachable code calls a function value of its signature.
- A package whose variables nothing uses no longer keeps the standard library for them when they are set up by ordinary calls: a package that declares time zones, times, copied and sorted slices, formatted errors, parsed numbers and URLs and a logger, of which a program calls one function that uses none of them, goes from 305 to 15.7 KB minified (89 to 6.0 KB gzipped, `TestBundleSize/unusedvars`), and a program that imports `net/http` for its constants from 112 to 11.5 KB (35 to 4.7 KB gzipped, `httpstatus`). The analysis of package initialization (`internal/lower/effects.go`) took these initializers as effects:
  - The analyses of blocking functions and of initializers without effects are redone until both stay the same, and code that is not reachable keeps what the round before found about it. It went back to the first, conservative result, so an initializer that alone calls a function had an effect again as soon as it was left out, and every other round kept it: package log's `std`, whose `New` locks a mutex that writing holds, and with it `os.Stderr` and syscall.
  - A function that calls a function value it is passed has the effects of that function, a function literal or a declared function, instead of an unknown one: `strings.ToUpper`, `strings.Fields`, `strings.Map`, `slices.SortFunc`, and a program's own.
  - `time.FixedZone`, times made from their parts or parsed, `log.New`, `slices.Concat`, `slices.Clone`, `maps.Clone`, `slices.Sorted` and `slices.Collect` over `maps.Keys` and the like, `fmt.Sprintf` and `fmt.Errorf` of values without methods, `url.Parse` and `netip`'s parsers have no effect besides their results, nor have the natives that format numbers. Appending to a package variable that is declared with a composite literal and never assigned copies it.
  - `crypto/internal/fips140/check` asks the runtime whether `GODEBUG` requests FIPS 140 mode, instead of keeping `internal/godebug` with its bisect support in every program that imports a package of crypto.
- A package variable imported from JavaScript with `//goesm:import` as a `js.Value` is declared with a pure expression, so that a bundler leaves it out when nothing uses it, and with it the module it comes from, unless that module has effects of its own. The conversion to any other type may run code of the value, such as a getter, and stays.
- A program that imports `net/http` only for its constants, `http.StatusNotFound` in a switch, goes from 390 to 111 KB minified (114 to 35 KB gzipped, `TestBundleSize/httpstatus`), and one calling `http.Get` from 603 to 562 KB (`httpget`). Importing net/http ran initializers that the analysis of package initialization took as effects, and these kept fmt, math/big, the server, X.509 and GODEBUG's tables in every such program:
  - A `//go:linkname` provider is kept, and its symbol registered, only when reachable code calls a function pulling it: net/http pulls net/textproto's `readMIMEHeader`, which kept the MIME parser with fmt.
  - net/http's server hands the runtime its request handler in the initializer of a package variable instead of an `init` function. `ListenAndServe` reads the variable, and the initializer runs in a program whose entry package has an exported function returning a `Handler`, of which the export wrappers make a fetch handler.
  - syscall/js's natives that read JavaScript values or make new ones (`Global`, `Value.Get`, `Type`, `Truthy`, `String`, `FuncOf`, …) have no effect for the analysis, as reading a field of a Go struct has none: the wasm port's feature checks of net/http call them. Writes, calls and `New` stay effects.
  - So do `os.Getenv`, `syscall.Getenv` and the lookup of a GODEBUG setting (`internal/godebug.Setting.Value`), which read the environment once and cache it, and goesm's natives for strings, strconv and unicode, which compute their results from their arguments alone.
  - The analysis skips a block or a case that is only a call of `panic`, and the clauses of a switch on a constant that never run, as Go compiles no code for them: crypto/x509's `anyPolicyOID` formats a panic message with `fmt.Sprintf`, and `os.NewFile`, behind `os.Stdin`, checks the file's type in a case of `runtime.GOOS` for the BSDs. Closing a channel the initializer made is no longer an effect either (context's `closedchan`).

- `net/http`'s client leaves out the Transport's own connections, with TLS, HTTP/2, X.509 and the elliptic curves, when no package of the program but net/http gives a Transport a dialer other than a `net.Dialer`'s or `net.Dial`: every request then goes through `fetch`. The Transport's dialing of the connections its idle pool hands out and `DefaultTransport`'s `Proxy`, `ProxyFromEnvironment`, which only dialing calls, are left out with them. A package calling `http.Get` goes from 2.6 MB to 603 KB minified (757 to 167 KB gzipped, `TestBundleSize/httpget`), and `compare/rpc`'s Connect client from 951 to 395 KiB gzipped. A Transport that would still need its own connections, one with a `net.Dialer` that sets a local address, a resolver or a control function, or any Transport on a host without `fetch`, returns an error; on a JavaScript host it could only fail to dial.
- A package variable initialized with `regexp.MustCompile` or `regexp.Compile` of a valid constant pattern is left out with its initializer when nothing uses it, as other initializers without effects are: importing a package with such variables kept regexp, with Go's parser and engines, in every bundle (118 KB to 10 KB minified for `TestBundleSize/unusedre`).
- `fmt.Sprintf` and `fmt.Errorf` with a constant format of verbs for strings, booleans and numbers no longer keep fmt's printer, with `reflect`, for the values JavaScript formats differently (an `int` past 2^53, a float `toFixed` does not format as strconv does): the runtime formats those as fmt does. A package calling `Sprintf("%s has %d items", ...)` goes from 34.8 to 11.2 KB gzipped.
- The initializers of `encoding/json` (the makers of the errors of the runtime's decoder), `reflect` (its `TypeOf` for the same errors), `net/netip` (`unique.Make`), `internal/godebug` (its update function, which the runtime now gets at the first lookup of a setting) and `syscall` (the host's `fs`, `process` and `path` and the flags of its `open`) no longer run in a program that imports these packages without using what they set up. A package that imports a package using `encoding/json` and `net/url`, and calls only a function that needs neither, goes from 28.3 to 10.3 KB minified (`testdata/bundlesize/unusedinit`), and one using only `time` (`timeonly`) from 33.1 to 26.5 KB.
- A function of the standard library stored in a function field of a struct, in a composite literal or an assignment, is left out when reachable code never calls or reads that field: the field's value is then never called.
- The vendored `golang.org/x/net/idna`'s `ToASCII`, which `net/http` calls on a host that is not ASCII, encodes with the Punycode profile without going through the mapping and validation of the other profiles, which kept the IDNA and bidi tables (about 140 KB minified) in every program with an HTTP client. The Punycode profile maps and validates nothing, so the result is the same.
- `crypto/rand.Read` reads from the host's random source without FIPS 140's CTR_DRBG, which kept AES in every program reading random bytes. FIPS 140 mode cannot be enabled in a goesm program, and Go reads from the operating system outside it too.
- A package whose exports return or take values of an interface type, `any` for one, keeps the methods JavaScript can call only for the types stored in values of the interface types that reach JavaScript: those of the exports, those an exported function converts to another interface type, and those the program's own packages convert to one of these, and the interface types inside the values converted to any of them (a `[]Value` in an `any`). A value of another interface type that a package of the program stores a pointer in, an `*http.Client` as a Connect `HTTPClient`, kept every method of its type. `TestBundleSize/ifacehandle` goes from 121 KB to 26 KB minified.
- The branch of an `if` statement whose condition is a constant that never runs it, `const debug = false; if debug { ... }`, is not lowered, as Go compiles no code for it, and calls in it no longer keep their callees.

### Performance

- A Go function that crosses to JavaScript, as a result or inside an `any`, is wrapped in one closure instead of two and an entry of a `WeakMap`, and is called without arrays for its arguments when it has at most one parameter. A handle that gets its methods when it crosses, such as a `*Box[int]` inside an `any`, shares them with the other handles of its type instead of having a wrapper for each method. Setting up what stands for one component of a page, a lookup function, three functions and a handle taken through it, takes 1.3 instead of 12.2 µs on Node.js and 1.6 instead of 6.3 µs on Bun, and holds 1.4 instead of 3.3 KB; a full garbage collection with 10,000 of them alive takes 9 instead of 31 ms on Node.js, and a call of a `func(string) string` 23 instead of 41 ns (35 instead of 79 on Bun).
- Appending structs and arrays to a slice makes fewer copies (`testdata/programs/structmoves`). A slice that `x = append(x, v)` made, and that nothing else refers to, grows without copying its elements; it copied each of them four to five times on the way to a large slice. The last use of a local struct or array variable, such as the `append` at the end of a loop that fills it, takes the variable's value without a copy. A range variable that is used as a whole is copied only where it is used, so a loop that keeps some of the elements does not copy the others. Appending 1,000 structs of two integers, 300 times, takes 3.6 instead of 6.7 ms under Node.js and 9.8 instead of 22.5 ms on Bun, and filtering 1,000 structs, 200 times, 3.6 instead of 5.8 ms and 7.7 instead of 13.4 ms.
- `x = x[i:j]` of a local slice variable or an unexported slice field, the pop of a stack or a queue, changes the slice header in place while nothing else holds it, as `x = append(x, ...)` does, instead of making a new header, and slices of structs and arrays append and reslice in place too (`testdata/programs/resliceinplace`). A queue of 200,000 steps, each taking the first element with `q = q[1:]` and appending, takes 3.1 instead of 4.2 ms under Node.js and 3.1 instead of 4.3 ms on Bun, and a lexer appending a struct for each token 1.4 instead of 1.8 ms and 2.1 instead of 2.9 ms.
- Maps with struct, array and interface keys hash a key without making a string of each of its fields. A struct of two integers, such as a point, is one number where they are below 2^25, a struct of one field is that field, a digest such as `[32]byte` a string of its bytes, and a `string`, `int` or `bool` in an `any` key is the value itself; other structs and arrays are one string of their fields. A lookup, a comma-ok lookup and `delete` do not copy the key, a map with pointer keys holds its values directly, as one with string keys does, and a `range` over the keys alone makes no array for each entry (`testdata/programs/mapkeys`). 30,000 steps on a grid of `map[point]bool` take 2.7 instead of 34 ms under Node.js and 2.1 instead of 24 ms on Bun, 40,000 updates of a `map[any]int` 1.9 instead of 20 ms and 1.6 instead of 18 ms, and ranges over the keys of a `map[string]struct{}` 0.54 instead of 1.3 ms and 0.55 instead of 1.7 ms.
- `strings.Trim`, `TrimLeft`, `TrimRight`, `IndexAny`, `ContainsAny` and `LastIndexAny` no longer fill a table of 256 booleans, a JavaScript array of its own, at each call: they look for the bytes at the ends of the string in the cutset, and `IndexAny` searches with a RegExp of the set, kept for the next call. `Fields` of an ASCII string is the engine's `match`, `FieldsFunc` slices the fields as it finds them, `EqualFold` compares ASCII in the runtime, and `Repeat` is the engine's `repeat` (`testdata/programs/stringsets`). For 200 lines of 30 bytes, `ContainsAny` and `IndexAny` take 14 instead of 308 µs under Node.js and 17 instead of 356 µs on Bun, and trimming each line four ways 101 instead of 675 µs and 73 instead of 525 µs. A package that only trims goes from 17.9 to 12.1 KB minified.
- `protojson.Marshal` and `Unmarshal` (`google.golang.org/protobuf/encoding/protojson`), with which connect-go encodes and decodes the JSON of each call, read and write the properties of generated messages in the runtime (`runtime/src/protojson.ts`) instead of going through protoreflect, whose descriptors, `protoreflect.Value`s and pointers computed from offsets cost 10 to 30 times as much. Decoding 20 lists of 10 to 50 tasks, and decoding and encoding them again (`compare/protojsonmsg`), takes 1.6 instead of 31 ms under Node.js and 1.8 instead of 37 ms on Bun; @bufbuild/protobuf takes 2.7 and 2.3 ms. A connect-go handler answering with 50 orders in JSON takes 0.78 instead of 7.2 ms under Node.js and 1.4 instead of 8.8 ms on Bun. A bundle with protojson grows by 8 KB gzipped.
  - `Any`, extensions, required fields, messages of the opaque API, indented output and every error go to protojson's own code from the start, so the results and the errors stay its own. `testdata/usecases/libs/protojsonkinds` compares random messages with every kind of field, and JSON broken in random places, with native Go.
  - The patches of a module's package now apply all together or not at all, and also compare the signatures of the functions they replace and the names they rely on (`//goesm:requires`) with the module's files, so another version of protobuf compiles from its own source. A patch of a module may add declarations and natives.
- `strings.Index`, `LastIndex`, `Count`, `Replace`, `ReplaceAll`, `HasPrefix` and `HasSuffix`, and with them `Contains`, `Cut`, `IndexRune`, `SplitN`, `TrimPrefix` and the others that search with these, use the engine's `indexOf`, `lastIndexOf`, `replaceAll`, `startsWith` and `endsWith`: a Go string's code units are its bytes, so they find the same bytes at the same offsets. Go's bodies looked for the first byte and went over to Rabin-Karp hashing, in JavaScript, and compared substrings made for each comparison (`testdata/programs/strfuncs`). Looking for each of 400 keys in a text of 40 bytes takes 20 instead of 37 µs under Node.js and 15 instead of 49 µs on Bun.
- A type assertion to a type whose values are never copied, `v.(float64)` or `s, ok := v.(string)` (a basic type other than a complex one, a pointer, a slice, a map, a channel or a function), compares the dynamic type with the type instead of calling the runtime's general `typeIs` and `copy` and the type's zero function, and a read of a map with such values, `m[k]`, `v, ok := m[k]` or `m[k] += x`, takes the zero value itself instead of a function that makes it (`testdata/programs/assertplain`). Reading 400 layers of a decoded document through `map[string]any` index expressions and comma-ok assertions takes 0.19–0.20 instead of 0.28–0.30 ms under Node.js and 0.32–0.35 instead of 0.36–0.38 ms on Bun; native Go takes 0.17 ms.
- `strconv.FormatFloat` and `AppendFloat` of a `float64` with format `'f'` and the shortest digits (precision -1) return the engine's own formatting of the number from 1e-6 up to 1e21, where it has the same digits and no exponent, instead of taking the digits apart and putting them together again (`testdata/programs/floatconv`). Appending 20,000 numbers takes 1.26–1.32 instead of 4.8–5.2 ms under Node.js and 1.06–1.30 instead of 8.2–9.2 ms on Bun; native Go takes 0.61 ms.
- `json.Unmarshal` into an empty interface, a `map[string]any` or a `[]any` that is nil reads the text with the engine's `JSON.parse` and converts the result into Go values, instead of scanning the text in JavaScript. A `[]byte` argument is decoded from its bytes, without first making a Go string of them. Invalid UTF-8, a number out of range, nesting deeper than 100 levels and any syntax error go to the one-pass decoder and Go's code as before, and so does text with a name repeated in an object, which the conversion tells by counting the strings it makes against the quotes of the text: `JSON.parse` drops the values before the last one, in which Go may report a number out of range or nesting too deep, and names that differ only in lone surrogates are the same Go string, for which `JSON.parse`'s order of the names gives the wrong value (`testdata/programs/jsonuntyped`). Decoding 106 KB of editor-like JSON into `any` takes 0.81–0.87 instead of 0.99–1.04 ms under Node.js and 0.95–0.98 instead of 1.24–1.27 ms on Bun, or 0.85–0.90 and 1.09–1.11 ms when the text has escaped quotes; native Go takes 1.6 ms.
- `json.Encoder`'s `Encode` encodes values of plain types in the runtime, as `json.Marshal` already did, honoring `SetEscapeHTML` and `SetIndent`: in Go 1.27 it goes through json v2, whose options are `uint64` flags, BigInts under goesm. Encoding a struct of strings, a slice of structs and a pointer 1,000 times goes from 33 to 6.4 ms on Node and from 49 to 7.4 ms on Bun, or from 28 to 4.5 and 45 to 4.6 ms with `SetEscapeHTML(false)`. Other values (a `MarshalJSON` method, a channel, …) still go through json v2, as in Go (`testdata/programs/jsonencoder`).
- `x = append(x, ...)` of a local slice variable appends in place while no other variable holds the variable's slice header: it stores the elements and increases the header's length when they fit in the capacity, instead of making a new header for each append. A variable qualifies when no function literal refers to it and its address is not taken; a flag next to it, which its appends set, is cleared by every other assignment and by every use that may copy the header (passing it to a function, storing it, converting it to an interface), so the next append makes a new header as before. An unexported slice field of a struct type, `w.b = append(w.b, c)` in a method of a byte writer, appends in place the same way, with the flag a property of the struct, when the package selects the field only directly from local variables and parameters of pointer type that no function literal refers to, and the appended values are computed without calls; a copy of the struct gets a header of its own (`testdata/programs/appendinplace`). A slice that outgrows its capacity is copied into an array without holes. Escaping a 23 KB string into a `[]byte` a byte at a time takes 140 instead of 250 µs under Node.js and 160 instead of 205 µs on Bun, writing 61 KB of JSON through the methods of a writer struct 400 instead of 530 µs and 430 instead of 660 µs, and appending 20,000 `int`s to a nil slice 315 instead of 420 µs and 260 instead of 930 µs.
- `[]rune(s)`, `for i, r := range s` and fmt's widths decode each rune without allocating: the runtime's decoder returned a new `[rune, width]` array for each rune that is not ASCII, and the loop of `range` destructured it. `string(runes)` writes the UTF-8 bytes of all the runes and makes the string a chunk at a time with the engine's UTF-16 decoder, as converting a `[]byte` does, instead of concatenating one string per rune. Over 13 KB of text with a few runes that are not ASCII in each line (`testdata/programs/runeconv` checks the results on invalid UTF-8 against Go's), `[]rune(s)` takes 80 instead of 165 µs under Node.js and 44 instead of 190 µs on Bun, `string(runes)` 56–80 instead of 118 µs and 75 instead of 215 µs, and `range` 34 instead of 110 µs and 30 instead of 135 µs.
- A program that searches a RuneReader that blocks, with a pattern goesm leaves to Go's engines, keeps every other method of `regexp.Regexp` synchronous: `Compile`, `MustCompile` and the `Match`, `Find`, `Replace` and `Split` methods of strings and byte slices. Go's engines read their input through an interface, whose `step` method blocks for such a RuneReader, so one such search made every search of the program async, also those of the patterns matched with a RegExp, and every function calling them. The regexp patch calls the engines with an input of a concrete type for strings and byte slices, for which goesm calls their synchronous clones, and only `MatchReader`, `FindReaderIndex` and `FindReaderSubmatchIndex` read a RuneReader (`testdata/programs/regexpwait`).
- A pattern whose ambiguity is followed only by states that can end a match without an empty-width assertion is translated to a RegExp, since the first way a backtracking matcher tries succeeds: `-?\d+\.?\d*`, which can split a run of digits between `\d+` and `\d*` and starts with a digit, kept Go's engines.
- `protojson.Unmarshal` (`google.golang.org/protobuf/encoding/protojson`) takes time linear in the size of its input. The decoder looked for the end of each string by converting the rest of the input to a string with `unsafe.String`, which under goesm copies those bytes, as a JavaScript string cannot share memory with a byte array, so decoding took time quadratic in the input's length. goesm now patches that function of the decoder to scan the bytes (`internal/natives/patch/google.golang.org/protobuf`), for the versions of the module that declare it: an array of 16,000 strings, 277 KB, is decoded in 239 ms instead of 570 ms under Node.js. Patches for packages of modules apply only to a file that still declares everything they replace (`TestModulePatch`), so another version of the module compiles from its own source (`testdata/usecases/libs/protojson`).
- A call through a function field of a struct type or a function parameter that only ever holds known functions, declared functions or function literals, blocks only if one of those does, as a call of such a variable already did. `sync.Pool`'s `Get` calls its `New` and stays synchronous unless the `New` of some pool blocks, and a function whose callers only pass it functions that never block stays synchronous although another function value of the same signature blocks. A function reachable code never calls, which goesm lowers as a stub, and a branch a constant condition never runs no longer make their callers async (`testdata/programs/funcfields`). A field that reflection can set, an exported field of a struct reflection reaches through a pointer in a program that calls `reflect.Value.Set`, also holds the function values reflection can get there: those Go code stores in interface values, and those of the fields of identical type it reaches (`testdata/programs/reflectset`, `reflectcopy`).
- A function variable or field that holds a method value or method expression of a concrete type, `h := hooks{onMove: c.add}`, holds that method, and a call through it blocks only if the method does: it made the caller async. A method value of an interface type, or of a mutex's `Lock` or `RLock`, still holds an unknown function (`testdata/programs/methodvalues`).
- `math.Mod`, `Max`, `Min`, `Frexp`, `Ldexp` and `Modf` are natives, and `Sin`, `Cos`, `Tan` and `Sincos` keep their octant in an `int`: their Go bodies took the float apart through a `uint64`, a BigInt.
- Arithmetic on integers of at most 32 bits stays on int32 values, which engines compute on in registers: an expression is computed modulo 2^32 and brought into the range of its type once, at its end and only where its result can be outside it, and a local `uint32` variable that is mostly used in such expressions holds the int32 with the same bits (`internal/lower/int32.go`). Each operation ended in `>>> 0`, whose results of 2^31 and more JavaScriptCore keeps as float64s. Hashing 64 KB takes 0.90 instead of 5.6 ms with SHA-256 on Bun, 0.88 instead of 23 ms with SHA-1 and 0.28 instead of 18 ms with MD5; on Node.js 0.91 instead of 1.24 ms, 0.58 instead of 0.92 ms and 0.48 instead of 0.53 ms.
- Keccak-f[1600] (SHA-3, SHAKE, ML-KEM, ML-DSA) runs on 32-bit halves of its lanes, and ML-DSA's field arithmetic on 16-bit halves of its products, instead of on BigInts. Issuing and verifying ML-DSA-65 JWTs takes 46 ms on Bun, as with @noble/post-quantum (`compare/pqjwt`).
- A struct or array argument is passed without a copy when the callee, a declared synchronous function, never modifies, addresses or keeps its parameter and either the argument is a local variable nothing else reaches or the callee writes no memory. A struct or array local variable or named result that no pointer, closure, go or defer statement reaches is returned without a copy.
- `string(a) == string(b)` of byte slices, the body of `bytes.Equal`, and `string(a) == "ascii"` compare the bytes without making strings. `encoding/binary`'s and `internal/byteorder`'s 64-bit loads and stores put the value together from two 32-bit halves: 3 BigInt operations for a load instead of 15.
- A program that also compiles a pattern the translation to a RegExp refuses, a pattern given at run time, or that matches from a `RuneReader` or with `Longest`, still matches each translated pattern with its RegExp. One such pattern made every pattern of the program use Go's engines. A translated pattern compiles for Go's engines on its first match from a `RuneReader` or leftmost-longest (`testdata/programs/regexpmixed`).
- A greedy `x*` or `x+` whose `x` matches the empty string only as its last choice, without a capture or an empty-width assertion, translates to a RegExp as `y*`, `y` being `x` without the empty string: goldmark's `(?:[ \t]|(?:\r\n|\n){0,1})*`, which matches one space or newline at a time, is `(?:[ \t]|\r\n|\n)*`.
- Go's regexp engines keep the runes around a position (`lazyFlag`) in a Number instead of a `uint64` BigInt, and `&a[i] == &b[j]` of slices compares the arrays and offsets without making the pointers, which the NFA did at each step. goldmark's raw HTML pattern takes 150 instead of 180 µs per match from a `RuneReader` on Node.
- A map with interface keys enters a key holding a pointer or a channel under the object instead of serializing the key at each access (`sync.Map`, caches keyed by `reflect.Type`).
- `crypto/rsa` verifies PKCS #1 v1.5 and PSS signatures with the public exponentiation on BigInts, and computes a public key's Montgomery constant on BigInts for verification and encryption, instead of on the 32-bit limbs of goesm's `bigmod` (`NewPublicModulus` and `ExpPublicVarTime`, which patches of `crypto/rsa` and `crypto/internal/fips140/rsa` call). Neither is secret, so the time may depend on them, as Go's own `ExpShortVarTime` does. The results and errors are Go's (`testdata/programs/rsaverify`). `base64`'s `Decode` no longer puts 8 bytes together in a `uint64`, a BigInt. Verifying an RS256 JWT with a 2048-bit key takes 0.15 instead of 2.0 ms under Node.js and 0.28 instead of 3.0 ms on Bun.
- `google.golang.org/protobuf`'s `legacyLoadFileDesc`, which decompresses the descriptor of a message type without protoreflect methods with `compress/gzip`, decompresses the slice itself (`internal/natives/patch/google.golang.org/protobuf/internal/impl`), with the same bytes and, for malformed input, the same errors (`testdata/usecases/libs/protolegacy`). Reading through `io.Reader` made it async in a program where some `Read` blocks, such as one reading HTTP responses from `fetch`, and with it the `String` method of every message, every `fmt.Sprintf` and protojson's decoder, which formats its errors. A Connect client's bundle has 198 async functions instead of 1,123.
- A function whose only `defer` statement is at the top of its body, calls a function that cannot recover a panic, and is synchronous keeps the deferred call in a local variable and runs it after a `try` block, instead of creating a `$rt.Defers` frame: 3 instead of 130 ns per call under Node.js and 12 instead of 50 ns on Bun (`SimpleDefers` in `testdata/semantics/panics`). A deferred call can recover if it calls `recover` directly: a function literal containing `recover`, or a declared function that calls it (`Program.Recovers`).
- Whether a type implements an interface type, as type assertions and type switches to interface types check, is cached per type: protobuf asserts its messages to `protoreflect.Message`, whose 16 methods were looked up at each assertion.
- A unary call of a connect-go client with the JSON codec to a local server takes 2.6 instead of 3.7 ms under Node.js and 1.9 instead of 3.2 ms on Bun; the client's own work, with `fetch` answered in the process, 0.86 instead of 1.66 ms and 1.34 instead of 3.66 ms.
- Decoding and encoding a TOML document with go-toml goes from 16 to 10 ms on Bun (`compare/invoice`), and rendering GFM with goldmark from 3.7 to 2.4 ms (`compare/gfm`).
- The blocking analysis resolves more dynamic calls to what they can reach (`testdata/programs/asyncprecise`; `testdata/programs/asyncflows` stores blocking values by other paths, whose calls still wait):
  - A variable, unexported struct field, parameter or result of interface type that only holds values of known types, never has its address taken, and receives every value from an assignment, a composite literal, an argument or a return, calls only the methods of those types (`internal/lower/ifacevars.go`). One `io.Reader` whose `Read` waits made every `Read` through an `io.Reader` block. Through `crypto/rand.Reader`, `crypto/rand.Read` became async. Through the decoder's reader, which the same generic code reaches, `json.Encoder.Encode` became async too. Engines that read only `inputString` and `inputBytes` in the patched `regexp` are now synchronous themselves, with no `$sync` clones.
  - A function variable may get its values from a call of a declared function whose function results are known, as `var copyenv = sync.OnceFunc(f)` does. A blocking `func()` elsewhere in a program made `os.Getenv` async through `syscall`'s `copyenv`, and with it `fmt`, `regexp` and `encoding/json` through `sync.Pool`s whose `New` called it.
  - Some function values are only stored in function variables with known values, and those variables are only called, stored in other such variables or compared with nil. These values no longer count for calls of unknown function values of the same signature: a blocking `func(string) string` in a package variable does not make a call through a `[]func(string) string` async.
  - The functions that a call passes as arguments no longer count when the call is in a function literal of a function that never runs. `sync.Once.Do` could be async in a program that does not use `sync.OnceFunc`, whose result calls it.
  - What JavaScript gives Go stays unknown: the arguments of the functions and methods JavaScript calls, those of an entry and the methods of the handles it gets, and the function values Go gives JavaScript, as results of these or arguments of a `//goesm:import`, which JavaScript may pass back (`test/js/poc.test.mjs`).

### Fixes

- The error of a `MarshalJSON` method that returns invalid JSON has Go's message and offset: goesm wrote "after array element" where Go writes "after array value", and the `Offset` of the `*json.SyntaxError` was the one in the method's output instead of the encoder's (`testdata/programs/jsonformat`).
- Messages of protobuf's opaque API (the default of edition 2024 for Go) that have a repeated message field can be encoded, decoded, merged and compared. The runtime reads the list, a `*[]*T`, as a `[]pointer`, which goesm did only for a field that holds the slice itself, and panicked with "unsafe pointer arithmetic on a pointer that does not point into a struct or array" (`testdata/usecases/libs/protoopaque`, also with fields that are decoded lazily).
- A pointer that reads a `[]*T` field as another type, such as protobuf's `(*[]pointer)(p)`, is the address of the field when it becomes an `unsafe.Pointer` again: it compared unequal to the field's address, arithmetic on it panicked, and converted back to `*[]*T` it still read the other type (`testdata/programs/unsafeoffsets`).
- A handle that JavaScript passes to a parameter of type `any` prints with the methods of what it holds: fmt printed a field of a type with a `String` method as its bare value, `&{0}`, if the program converted no value of the handle's type to an interface type itself (`testdata/semantics/jspassback`).
- The module cache no longer keeps a wrong module for a file edited while a build runs. goesm parsed the files and read them again later to make their cache keys, so the module of the old content was stored under the key of the new one: a dev server compiling while an editor saved twice went on showing the first save, also after a restart, until the file changed again. The key now has the content that was parsed, and a module is stored only while the files its lowering reads after that (embedded files, the sources of source maps) are the ones its key names.
- A function literal called through a conversion to another function type, `handler(func(n int) string { ... })(1)`, and one ranged over directly, `for x := range func(yield func(int) bool) { ... }`, build. The arrow function goesm lowers them to had no parentheses, so esbuild rejected the module.
- `json.Unmarshal` into a named empty interface type, such as `type anything interface{}`, stores `map[string]interface{}` and `[]interface{}` values as Go does. The runtime's decoder made maps and slices of the named type.
- A struct field of function type stored by an element of a slice, array or map of pointers, whose composite literal elides `&T` (`[]*T{{f: g}}`), counts as a value of the field. goesm missed such a store, so a call through the field was synchronous even when `g` blocked, and it used the Promise `g` returned (`testdata/programs/asyncprecise`).
- A type that a program has only as the result of a method that a template or reflection calls keeps its `String` and `Error` methods: `{{.At.Month}}` printed `1` instead of `January` (`testdata/programs/templatemethods`).
- Packages are initialized one after the other also when each is a module of its own (`goesm build -split`, `goesm emit-ts` and the dev servers that load its modules). A package whose initialization blocks awaits at the top level of its module, and JavaScript went on evaluating the modules that do not import it: another package's initialization ran while the first one waited, saw its state half built, and could find a mutex it held, which goesm lowers to one that does not wait as nothing else runs while packages initialize in Go ("goesm did not lower this Lock to one that waits"). Each module now also imports the last package before it, in the order of evaluation, whose initialization may block (`testdata/programs/splitinit`).
- A `sync.Once.Do` that finds the first call's function blocked in another goroutine waits for it to return, as in Go, when its own function may block: it panicked. goesm lowers such a call, which is async anyway, to a waiting variant, so a `Do` whose function cannot block stays synchronous; it still panics if it finds another goroutine's function blocked. `OnceFunc`, `OnceValue` and `OnceValues` wait the same way, and a function that panics makes the waiting `Do` calls return (`testdata/programs/oncewait`).
- The `[]byte` of a `json.Marshal` call that may block, one for a value whose `MarshalJSON` waits, is kept as the slice it returns when the function uses it only as `string(b)` and `len(b)`. goesm gave such a local the string of the fast encoder, which lowers only calls that do not block, so `string(b)` was the slice object, not a string, and `len` was undefined (`testdata/programs/jsonmarshalwait`).
- An exported function of an entry package that calls a function parameter is async when some function value of the parameter's type blocks, as JavaScript may pass it one that Go returned to it. The same holds for a function field of a struct type the exports take or return. A parameter no Go code passes such a function to, `func Apply(f func() string) string`, was taken to hold only what Go passes, and `Apply` computed with the Promise of a blocking `f` (`test/js/poc.test.mjs`).
- fmt formats a `uint` below zero, which goesm's numbers do not wrap to, as its `uint64` conversion, as Go prints `uint(0)-1` (18446744073709551615), instead of as a negative number (`testdata/programs/sprintfconcat`).
- Post-quantum cryptography matches native Go (`testdata/programs/pqcrypto`: ML-KEM, ML-DSA, SHA-3 and SHAKE, X25519, HKDF and every KEM, KDF and AEAD of `crypto/hpke`, including ML-KEM-768 + X25519):
  - Indexing a value of a type parameter whose core type is an array (`func polyAdd[T ~[n]fieldElement](a, b T)` in `crypto/internal/fips140/mlkem`) failed to lower ("interface conversion: types.Type is *types.Interface, not *types.Array") and the function became a stub that panics.
  - A function declared without a body and a one-argument `//go:linkname` pulls the function another package pushes to its symbol, as it does with two arguments: `crypto/internal/fips140hash.Unwrap`, which `hmac.New` and `hkdf.Key` call, panicked with `crypto/sha3` hashes.
  - `chacha20poly1305` (`crypto/hpke`'s ChaCha20-Poly1305, `crypto/tls`) panicked with "invalid buffer overlap of output and input": the vendored `alias.AnyOverlap` compared addresses from `reflect.Value.Pointer`, so every pair of slices overlapped. It compares backing arrays and offsets, like `crypto/internal/fips140/alias`.
- The initializer of an unused package variable is no longer left out when it changes a variable without pointers in it through its address, `var _ = add(&total)` where `add` writes `*p`, or an array through a slice of it.
- A package variable whose initializer passes a function literal that waits is initialized before the program goes on, also when the declaration before it in the file is a function that nothing calls. goesm took the literal for a part of that function, which never runs, and did not await it (`testdata/programs/asyncflows/atinit`).
- `encoding/json` follows the fixes of Go 1.27.2 to 1.27.5: a number out of the range of its float, `1e999`, leaves the field as it is and is 0 in an `any` instead of ±Inf, a map key of a string type is the string itself also when the type has a `MarshalText` method, and `UnsupportedValueError` holds the NaN or infinite value in its `Value` (`testdata/programs/jsonlegacy`).

### JS calling ABI

- A `time.Time` crosses as a `Date` of the same instant, both ways, also inside slices, maps, structs, pointers and an `any`: exported functions return a `Date` for it and take a `Date`, and `//goesm:import` functions get and return one. It crossed as an empty object, since its fields are unexported, and an argument was the zero time. A `Date` has milliseconds and no location, so a `time.Time` that comes back from JavaScript is in UTC, to the millisecond, as `encoding/json` decodes a `Date`'s JSON; `null` is the zero time, and a value other than a valid `Date` panics. A `*time.Time` is a `Date` or `null` instead of a handle. An embedded `time.Time` or `*time.Time` is a field named `Time` rather than promoting fields. A `Date` that JavaScript passes for an `any` is its JSON, a string, as `encoding/json` would decode it. TypeScript and the declaration files of `emit-ts -dts` type them `Date` and `Date | null` ([docs/js-exports.md](docs/js-exports.md#conversions)).

### Tools

- `goesm emit-ts -blocking` writes `<package>.blocking.json` next to each built package's module: the package's functions and function literals that block, each with the shortest chain of calls down to an operation that waits, through the calls of interface methods, function values and function parameters, naming a method or function that blocks among those each such call may reach, and from a `Lock` that waits to what blocks while the mutex is held ([docs/js-exports.md](docs/js-exports.md#functions-that-block)).
- The TS→Go source maps of `goesm emit-ts` (inline and in `<module>.ts.map`) name the `.go` files relative to the module's directory instead of by absolute path, so that they work where the tree is moved or published.

## v0.0.1-beta.9

Tagged on 2026-10-30. Changes since v0.0.1-beta.8: [v0.0.1-beta.8...v0.0.1-beta.9](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.8...v0.0.1-beta.9).

### Bundle size

- A Cloudflare Worker serving one Connect service with connect-go bundles to 1.9 MB minified (457 KB gzipped) instead of 4.5 MB (1.18 MB gzipped), imports in 210 ms instead of 570 ms on Node and answers a unary call in 215 µs instead of 340 µs (`testdata/usecases/worker`, `TestUseCaseWorker`):
  - Package variable initializers and `init` functions with no effect besides computing their variables are left out when reachable code does not use those variables: net/http's TLS defaults, crypto/tls's tables, nistec's P-256 table and x/text's normalization tables kept TLS, X.509 and elliptic curves.
  - The self-tests of `crypto/internal/fips140`, which run only in FIPS 140 mode, no longer keep the hashes, AES and the key derivations through the `init` functions that pass them.
  - Only the entry packages are roots of reachable code: the other packages of the module count for what the entries use, so a server leaves out the client of its generated connect-go package, with net/http's client.
  - Reflection's `MethodByName` with a constant name keeps the methods of that name only of the types stored in interface values, as Go's linker does: protobuf's descriptor formatting calling `Get` kept `http.Client.Get`.
- The same Worker bundles to 1.70 MB minified (413 KB gzipped):
  - A program that serves requests only through `fetchHandler` no longer stores a `*http.Server` in an interface value, whose type descriptor kept crypto/tls, crypto/x509 and math/big for reflection.
  - The method table of a type that reachable code never stores in an interface value is empty: no type assertion, interface call or reflection looks it up, and the signatures of its methods kept the types they mention.
  - The method table of an unnamed struct type with promoted methods is set up in a pure initializer, so that bundlers drop the type with the methods it keeps when nothing uses it: encoding/json/v2's wrappers of `Marshaler` and the like were always kept.
  - Initializers of the form `var x, _ = f()` with no effect besides computing `x` are left out when reachable code does not use `x`, as single-value ones are: edwards25519's base points.
- The same Worker bundles to 1.52 MB minified (369 KB gzipped): `encoding/json`'s `Marshal` and `Unmarshal`, for the values the runtime does not handle itself, run the encoder and decoder of encoding/json's own implementation (`GOEXPERIMENT=nojsonv2`), changed to return what Go 1.27's default, json v2 with v1 options, returns: the same errors, partial results, map keys, struct tag names and output. json v2, jsontext and their tables are left out (the json code of the Worker shrinks from about 190 KB to 47 KB), unless the program declares a method named `MarshalJSONTo` or `UnmarshalJSONFrom`, which only json v2 calls. `testdata/programs/jsonlegacy` compares 5,000 random cases with native Go.

### Fixes

- `reflect.Type`'s `String` of an unnamed struct type shows the fields' tags, as Go does (`struct { F int "json:\"f\"" }`), and is `struct {}` for an empty one.

### Blocking analysis

- Blocking is decided again for the code reachable from the entries: code that never runs does not make other code async. In the Worker, the `io.Pipe` of connect-go's and net/http's clients made `io.Reader`'s `Read` block, and through protobuf's `Format` methods every `fmt.Sprintf` and `fmt.Errorf`.

## v0.0.1-beta.8

Tagged on 2026-10-21. Changes since v0.0.1-beta.7: [v0.0.1-beta.7...v0.0.1-beta.8](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.7...v0.0.1-beta.8).

### JS calling ABI

- A `//goesm:import` function may have a body, such as `{ panic("goesm:import") }`, which goesm replaces with the import, so that `go build` and `go vet` accept the package without an empty assembly file.
- An entry whose exported functions take a pointer to a struct type of another package, whose methods return a pointer to the same type, gave that type its JS methods twice, which esbuild rejected ("The symbol ... has already been declared"). It gives them once.
- `//goesm:import "<module>" <export> lazy` imports the module with a dynamic `import()` on the first call of the function, so that a bundler splits it into a chunk of its own. The function blocks like an `await` import ([docs/js-imports.md](docs/js-imports.md#the-directive)).
- A nil slice or map that Go passes to JavaScript, as an exported function's result or a `//goesm:import` function's argument, is an empty array, `Uint8Array`, object or `Map` instead of `null`, as JavaScript code would return, and result types no longer include `| null`. JavaScript may still pass `null` for one.
- A `js` struct tag names a field in JavaScript ahead of its `json` tag: `` ID int `json:"id" js:"ID"` `` is `ID` in JavaScript, and `js:"-"` leaves a field out.

### syscall/js

- `Get`, `Index`, `Length` and `Call` work on booleans, numbers and strings as property accesses do in JavaScript (`js.ValueOf("abc").Length()` is 3) instead of panicking. `undefined` and `null` still panic with a `*js.ValueError`.
- The new package `github.com/goesm-dev/goesm/promise` waits for a Promise: `promise.Await(p)` returns its value, or its rejection reason as a `js.Error`, so that `errors.As` reaches an `AbortError`. goesm compiles it to `await`; with Go's WebAssembly port it waits with `then` callbacks ([docs/dom.md](docs/dom.md#promises)).
- The new package `github.com/goesm-dev/goesm/jscompat` gives Go code JavaScript's behaviour where Go's differs: `RegExp` for patterns in JavaScript's syntax (lookaround, backreferences), `Normalize` (NFC, NFD, NFKC, NFKD), `Round` as `Math.round`, the engine's `Cos`, `Sin` and other `Math` functions, and `UTF16Offset`, `ByteOffset` and `UTF16Len` for UTF-16 offsets such as `selectionStart` ([docs/go-and-js.md](docs/go-and-js.md)).

### Tools

- `goesm emit-ts -dts` also writes a declaration file of each built package's exports, `<package>.d.ts`, which imports no other file ([docs/js-exports.md](docs/js-exports.md#typescript)).
- The warning about functions goesm cannot lower yet lists only those that code reachable from the program's roots may call, and names them without `-v`, which adds each one's position and reason. A program printing with `fmt` was warned about 19 functions of `internal/abi` and `internal/bytealg` it never calls.

### regexp

- A constant pattern is matched with the engine's `RegExp` also when a search by backtracking can take time quadratic in the input, instead of only linear: a pattern that can start anywhere and rescans, such as `\d+x` or `(\w+)@(\w+)`, and one that tries each split of a run once, such as `^(\S+)\s+(.*)$` or `unicode-range:\s*([^;]+);`. A program whose patterns are all of this kind no longer keeps Go's parser and engines, about 55 KB gzip. Patterns that can take longer, such as `(a+)+b` or `\d+\d+$`, still keep them. The Image app of richinosan/toolbox, with its 14 patterns compiled by `regexp.MustCompile` instead of its own wrapper of JS `RegExp`, goes from 120.0 KB to 81.9 KB gzip (79.2 KB with the wrapper).

### Bundle size

- A string constant with non-ASCII text, such as Japanese, is a JS string literal of that text, converted to Go's bytes once when the module loads, instead of a `\x` escape per byte. A string that a `syscall/js` call takes is the text itself, with no conversion. `goesm build` writes such text as UTF-8 instead of `\u` escapes. A package of 300 Japanese messages went from 62.0 KB to 27.5 KB minified, and from 8.1 KB to 7.5 KB gzip.
- A `//goesm:import` function that returns `js.Value` wraps the value directly, instead of going through the converter of JS values to Go values, which a program that imports only such functions no longer keeps.
- `syscall` gets the host's `fs`, `process` and `path` from the runtime once, and `js.Value.Get` is a plain property read. Before, every `Get` checked for those three names.
- `time` keeps the parser of a time zone's rule string (the TZ string after the last transition) only when the program loads time zone data, such as with `time.LoadLocation`.
- A call of `strconv.FormatFloat` or `AppendFloat` with bitSize 64 and a constant format `'e'`, `'E'`, `'f'`, `'g'` or `'G'`, and of `strconv.ParseFloat` with bitSize 64, converts with the engine's number formatting and parsing, giving Go's results (checked against Go on about 17,000 cases). A program that converts only such floats no longer keeps `strconv`'s float conversions and their tables, about 25 KB minified.
- `fmt.Print`, `Println` and `Printf`, and `Fprint`, `Fprintln` and `Fprintf` to `os.Stdout` or `os.Stderr`, write the formatted string to the host's standard output or error directly when the program never assigns those variables, takes their address or closes them, instead of through `*os.File`, `internal/poll` and `syscall`'s file table. `Println` and `Print` of strings, booleans and numbers of the predeclared types are concatenated as `Sprintf` is. A package that calls `fmt.Println("n =", n)` goes from 49.4 KB to 30.7 KB gzip.
- `strings.Replacer` is one JS `RegExp` of its old strings, with Go's order of matching, including empty old strings. A program that uses it no longer keeps Go's trie and byte replacers.

With these, the Image app of richinosan/toolbox went from 92.1 KB to 79.3 KB gzip and the Calendar app from 31.5 KB to 30.4 KB.

## v0.0.1-beta.7

Tagged on 2026-10-17. Changes since v0.0.1-beta.6: [v0.0.1-beta.6...v0.0.1-beta.7](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.6...v0.0.1-beta.7).

### Bundle size

- A `switch` whose cases are all constants of a boolean, string or number type (not `int64` or `uint64`) is a JS `switch` on the tag, instead of a chain of comparisons selecting a case index.
- `unicode.ToUpper` and `ToLower` beyond ASCII are the engine's `toUpperCase` and `toLowerCase` of the rune, with Go's simple mapping where the engine's full mapping gives several runes. A program that converts case no longer keeps `CaseRanges`, about 10 KB minified. A case pair added in a later Unicode version than the engine's is left unmapped.
- A call of `slices.Sort` (also through `sort.Ints` and `sort.Strings`) whose element type is an integer or string type where it is called goes to the engine's sort directly. A program that sorts only those no longer keeps `slices.Sort` and its pdqsort, about 7 KB minified.

## v0.0.1-beta.6

Tagged on 2026-10-17. Changes since v0.0.1-beta.5: [v0.0.1-beta.5...v0.0.1-beta.6](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.5...v0.0.1-beta.6).

### Blocking analysis

- A call of a variable of function type that is only ever assigned function literals, declared functions or nil, and whose address is never taken, blocks only if one of those does. Before, it blocked as soon as any function value of its signature in the program did, so in an app built as one program (gosfc) a Vue component whose setup calls such a variable could become async, and Vue then could not use its setup.

## v0.0.1-beta.5

Tagged on 2026-10-17. Changes since v0.0.1-beta.4: [v0.0.1-beta.4...v0.0.1-beta.5](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.4...v0.0.1-beta.5).

### JS calling ABI

- A handle that reaches JavaScript inside an `any`, such as a pointer to an instantiation of a generic type returned by a lookup function, has its exported methods, as a handle of a type named in an exported signature does; so does a handle inside a slice, map or struct in that `any`, and a handle one of their methods returns. JavaScript can pass any handle where an interface it implements is expected, also when Go never converts its type to that interface. gosfc reads the `vue.Ref` bindings of a component this way.
- `goesm emit-ts` and `goesm build -split` take several packages and build them as one program: each is an entry with the JS calling ABI, and the packages they share are lowered once, so their modules share state. An entry that another entry imports is called by it as Go code, not through the JavaScript wrappers. gosfc builds all the components of an app as one program this way.
- A `//goesm:import` function can return a pointer to a non-struct type, such as `*string`: `null` or `undefined` becomes nil, any other value a pointer to it. Parameters take such pointers too.
- A function made by `js.FuncOf` returns its result directly unless its own Go function blocks. Before, as soon as one function passed to `js.FuncOf` blocked, every one returned a Promise.

### Standard library

- `time.Local` follows the host's time zone rules: a time on the other side of a daylight saving transition has that side's offset, as a JavaScript `Date` does, instead of the offset at start-up. Zones are named by their offsets, as `UTC-5`. `IsDST` reports whether the offset is larger than the one 182 days before or after, which differs from Go's in zones whose daylight saving time moves clocks back, such as Europe/Dublin.

### Bundle size

- A method called through an interface is kept only if the program stores a value of its type in an interface. A program that calls some `String` or `Error` method, as one that reads `err.Error()` does, no longer carries `time.Time`'s formatting. Without package reflect, storing a value in an interface no longer counts as storing what it contains (the `chan time.Time` of a timer).
- `strconv.IsPrint` and the quoting of `strconv.Quote` ask the engine's Unicode tables instead of carrying Go's (7 KB), and floats are formatted with the engine's integer formatting instead of `formatBase10`. Characters newer than the engine's Unicode version are not printable.

## v0.0.1-beta.4

Tagged on 2026-10-06. Changes since v0.0.1-beta.3: [v0.0.1-beta.3...v0.0.1-beta.4](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.3...v0.0.1-beta.4).

These changes make the generated code faster and its bundles smaller, so that it comes closer to hand-written JavaScript. Nothing changes how Go code or its JavaScript callers are written.

### Performance

- An interface value of a type whose methods are called through interfaces is an instance of a box class that holds the type's methods. An interface call is a method call on that value, and a pointer to a struct is its own interface value, so converting it allocates nothing. [#86](https://github.com/goesm-dev/goesm/pull/86) [#88](https://github.com/goesm-dev/goesm/pull/88)
- A run of assignments to one int64 or uint64 field works on a local copy that is stored back once, so V8 keeps the value in a machine word. Rand64 goes from 33 to 14 ms on Node.js, as fast as hand-written JavaScript with BigInt. [#78](https://github.com/goesm-dev/goesm/pull/78)
- `iter.Pull` and `Pull2` step simple sequence literals as JavaScript generators instead of switching goroutines. fmt, encoding/json and sort stay synchronous in programs that use `iter.Pull`. [#80](https://github.com/goesm-dev/goesm/pull/80) [#83](https://github.com/goesm-dev/goesm/pull/83)
- The array, offset and length of a slice that a loop indexes are loaded once before the loop. NBody goes from 1.20× to 1.03× hand-written JavaScript on Node.js. [#87](https://github.com/goesm-dev/goesm/pull/87)
- `json.Unmarshal` into a pointer of a known type decodes without boxing, and JSON arrays are made at their exact length. Allocation per call against hand-written JavaScript goes from 2.33× to 1.84× for the JSON kernel and from 2.16× to 1.66× for Handle. [#89](https://github.com/goesm-dev/goesm/pull/89)
- `slices.Sort` sorts integers that fit in 32 bits in an Int32Array and string slices in place. The Sort kernel goes from 1.12× to 1.00× hand-written JavaScript on Node.js and from 1.23× to 1.07× on Bun. [#90](https://github.com/goesm-dev/goesm/pull/90)
- Benchmark at [#84](https://github.com/goesm-dev/goesm/pull/84): goesm's geometric mean is 1.03–1.10× native Go, and its total time is the shortest of the four compilers on every runtime. [#84](https://github.com/goesm-dev/goesm/pull/84)

### Bundle size

- A package whose `json.Unmarshal` calls all decode into types the runtime always decodes itself (no methods, plain tags, no arrays, and no interface that could already hold a pointer) no longer imports encoding/json. The runtime checks the input, decodes with Go's merge rules and returns encoding/json's own errors. A program that only decodes JSON into a slice of structs goes from 553 to 36 KB minified (152 to 12.6 KB gzip), and its startup on Node.js from 57 to 7 ms. [#98](https://github.com/goesm-dev/goesm/pull/98)
- A program whose regexp patterns are all known at compile time matches them with the engine's RegExp when the translation finds the same matches in linear time, and regexp's parser and engines are left out. `strconv.Atoi`, `strings.TrimSpace` and `strings.Split` no longer pull in unicode's tables or NumError's methods. A calendar package that parses dates grows by 1.9 KB gzip with strings and strconv, down from 10.2 KB, and by 4.5 KB with a regexp, down from 55.6 KB. [#85](https://github.com/goesm-dev/goesm/pull/85)
- Method tables keep a method only when reachable code calls it through an interface, as Go's linker does. unicode's category and script tables are dropped when no regexp pattern can use them. A Markdown bundle goes from 215 to 163 KiB gzip. [#82](https://github.com/goesm-dev/goesm/pull/82)
- More package variable initializers count as side-effect free, empty init functions are not emitted, and strconv computes its 128-bit powers of ten on demand. The neverthrow comparison's standard library bundle goes from 101 to 52 KiB gzip. [#81](https://github.com/goesm-dev/goesm/pull/81)
- `fmt.Errorf` and `fmt.Sprintf` with constant formats turn `%w`, `%q` and error operands into string concatenation, and struct descriptors are more compact. The Vue comparison's size goes from 2.16× to 1.22× Vue's. [#79](https://github.com/goesm-dev/goesm/pull/79)

### Fixes

- `json.Unmarshal` of `-0` into an unsigned integer returns Go's error instead of storing 0. [#98](https://github.com/goesm-dev/goesm/pull/98)
- Exported struct fields whose names start with a non-ASCII upper-case letter are exported, and unexported ones with non-ASCII names are not. [#81](https://github.com/goesm-dev/goesm/pull/81)

### Comparison suite and CI

- compare/ follows Vue 3.5's reactivity algorithm and adds Go packages written with bundle size in mind next to the standard library versions. [#79](https://github.com/goesm-dev/goesm/pull/79) [#81](https://github.com/goesm-dev/goesm/pull/81)
- CI runs of a pull request no longer cancel the push run on `main` after a merge. [#77](https://github.com/goesm-dev/goesm/pull/77)

## v0.0.1-beta.3

Tagged on 2026-10-06. Changes since v0.0.1-beta.2: [v0.0.1-beta.2...v0.0.1-beta.3](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.2...v0.0.1-beta.3).

JavaScript calls Go exports with plain JavaScript values, bundles are much smaller, and syscall/js calls are fast enough for DOM code. The new comparison suite measures goesm against popular JavaScript libraries, and the speedups it led to are part of this version.

### Breaking changes

- **Exported functions and methods take and return plain JavaScript values.** [#68](https://github.com/goesm-dev/goesm/pull/68)
  - A string is a JS string, a slice is an array, a struct is a plain object whose properties are named as encoding/json names the fields, and a map with string keys is a plain object, any other map a Map.
  - A final `error` result is thrown as a `GoError`. Passed back to Go, the `GoError` is the Go error again.
  - A function returning an `http.Handler` gives a fetch handler: `export default { fetch: Handler() }`.
  - Pointers to struct types with methods, non-empty interfaces and channels pass as handles whose methods convert in the same way.
  - TypeScript sees the JavaScript types.
  - **Migration:** remove the hand-written conversions. Calls of `rt.fromJSString`, `rt.toJSString`, `rt.sliceLit`, `rt.toArray` and `rt.icall(err, "Error")` must go, and the entry module no longer re-exports the runtime as `$runtime`. See [docs/js-exports.md](docs/js-exports.md).

### New features

- `syscall/js` calls whose arguments are booleans, numbers, strings, `js.Value`, `js.Func` or `nil` compile to direct JavaScript property accesses and calls. `add(1, 2)` through syscall/js goes from 173 to 23 ns on Node.js. Libraries written for `GOOS=js`, such as `honnef.co/go/js/dom/v2`, work unchanged. [docs/dom.md](docs/dom.md) explains how to use the DOM from Go. [#72](https://github.com/goesm-dev/goesm/pull/72)
- compare/ does the same work in a Go package built by goesm and in JavaScript with a popular library, and reports gzip size and time under Node.js and Bun. It covers luxon, neverthrow, connect-es, React, VitePress's markdown-it, Astro's remark, Vue's reactivity and Tailwind CSS. [#71](https://github.com/goesm-dev/goesm/pull/71) [#76](https://github.com/goesm-dev/goesm/pull/76)

### Bundle size

- Method tables list only the methods that can be called dynamically, as Go's linker does. Package variables whose initializers have no side effects are dropped when unused, and time reads the host's UTC offset without syscall/js. [#70](https://github.com/goesm-dev/goesm/pull/70)
- The entry module no longer re-exports the runtime. [#68](https://github.com/goesm-dev/goesm/pull/68)

| `goesm build -minify`, gzip -9 | v0.0.1-beta.2 | v0.0.1-beta.3 |
| --- | ---: | ---: |
| No standard library | 23,619 B | 3,561 B |
| Six `time` functions | 47,774 B | 13,510 B |
| `fmt.Sprintf` | 140,505 B | 94,778 B |
| `regexp`, `strconv` and `time` | 131,053 B | 93,887 B |

### Performance

- fmt's `Sprintf` and `Errorf` format errors and Stringers with `%v` and `%s`, and `Errorf`'s one `%w`, by string concatenation. `range []byte(s)` ranges over the string without copying it, and `utf8.Valid` no longer reads 64-bit words. [#71](https://github.com/goesm-dev/goesm/pull/71)
- Non-ASCII strings of 64 bytes and more cross the JavaScript boundary through the engine's UTF-8 encoder and decoders. More bounds checks are left out, and range loops over slices of structs read the fields they use instead of copying each element. [#73](https://github.com/goesm-dev/goesm/pull/73)
- Zero values are module constants, struct pointers converted to interfaces reuse their interface value, and field and element pointers are cached on their object instead of in WeakMaps. [#74](https://github.com/goesm-dev/goesm/pull/74)
- A function that blocks only through some of its arguments gets a synchronous version for calls whose arguments cannot block. `fmt.Sprintf` no longer becomes async in programs that import net/http. [#75](https://github.com/goesm-dev/goesm/pull/75)
- In the comparison suite, [#71](https://github.com/goesm-dev/goesm/pull/71) takes the Vue workload from 102 to 42 ms, [#73](https://github.com/goesm-dev/goesm/pull/73) brings VitePress (goldmark) to 0.62× its earlier time on Node.js and 0.47× on Bun, [#74](https://github.com/goesm-dev/goesm/pull/74) makes the Vue workload a further 2.2–3.2× faster, and [#74](https://github.com/goesm-dev/goesm/pull/74) and [#75](https://github.com/goesm-dev/goesm/pull/75) each make connect-es 10–20% faster.

### Fixes

- protobuf's repeated message fields lost elements: a response with 10 messages came back with some of them nil. [#69](https://github.com/goesm-dev/goesm/pull/69)
- When the fast path of `fmt.Sprintf` fell back to fmt's own code, it called the operands' `Error` and `String` methods twice. [#73](https://github.com/goesm-dev/goesm/pull/73)

## v0.0.1-beta.2

Tagged on 2026-10-05. Changes since v0.0.1-beta.1: [v0.0.1-beta.1...v0.0.1-beta.2](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.1...v0.0.1-beta.2).

Go code calls JavaScript and TypeScript with the new `//goesm:import` directive.

### New features

- A function declared without a body, or a package variable without a value, imports an export of an ES module. [#58](https://github.com/goesm-dev/goesm/pull/58)

  ```go
  //goesm:import "./format.ts" formatPrice
  func formatPrice(yen int, currency string) string
  ```

  - Arguments and results are converted according to the Go types: strings, numbers, slices, maps, structs named as encoding/json names their fields, functions, `js.Value` and `any`.
  - A final `error` result receives a thrown exception or a rejection, and `await` makes a function that returns a Promise a blocking Go function.
  - A call costs a few nanoseconds more than the same call from JavaScript, and 3 to 160 times less than through syscall/js.
  - See [docs/js-imports.md](docs/js-imports.md).
- A function imported without `await` that returns a Promise panics with a message naming the directive, instead of converting the Promise to a wrong value. A thrown string, null or number becomes an `Error`. [#67](https://github.com/goesm-dev/goesm/pull/67)
- `goesm build` keeps `node:`, `bun:` and `cloudflare:` imports external, and reports a module that `//goesm:import` names but that cannot be found as the user's error. [#67](https://github.com/goesm-dev/goesm/pull/67)

### Performance

- 64-bit bitwise operations on int64 and uint64 values that are BigInts, such as struct fields, run on machine words in V8. Rand64 goes from 137 to 51 ms on Node.js. [#64](https://github.com/goesm-dev/goesm/pull/64)
- `iter.Pull` switches between coroutines by resolving Promises instead of channel operations: from about 1.7 to 0.75 µs per value on Node.js. [#65](https://github.com/goesm-dev/goesm/pull/65)
- Conversion of non-ASCII strings between UTF-8 and UTF-16 is faster on Node.js and several times faster on Bun. [#58](https://github.com/goesm-dev/goesm/pull/58)
- `json.Marshal` by a generated encoder checks its text with the UTF-8 it encodes instead of a regular expression scan. [#66](https://github.com/goesm-dev/goesm/pull/66)

## v0.0.1-beta.1

Tagged on 2026-10-05. Changes since v0.0.1-beta.0: [v0.0.1-beta.0...v0.0.1-beta.1](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.0...v0.0.1-beta.1).

This version changes how goesm represents Go values and lowers Go code, so that the output runs at the speed of hand-written JavaScript. On the benchmark at [#53](https://github.com/goesm-dev/goesm/pull/53), goesm's geometric mean is 1.00–1.07× native Go, against 0.91–1.08× for hand-written JavaScript. It also defines what goesm supports by use case, serves HTTP, and rebuilds incrementally.

### New features

- [docs/use-cases.md](docs/use-cases.md) lists the typical code that works on Node.js, at the edge, in the browser and as a library imported from JavaScript or TypeScript, each row checked by a test or by hand. [#49](https://github.com/goesm-dev/goesm/pull/49)
  - `http.ListenAndServe` serves through `node:http`, `Bun.serve` or `Deno.serve`, and `rt.fetchHandler` turns an `http.Handler` into a fetch handler for Cloudflare Workers.
  - The net/http client follows redirects outside browsers.
  - Generated files start with `// @ts-nocheck`, so strict projects such as Next.js and Vite accept them as they are. Callers still see the Go API's types.
- Incremental builds: goesm caches the TypeScript module of every package it lowers, in `goesm/modules` under the user cache directory or in `$GOESMCACHE`, and lowers only the packages that changed. `GOESMCACHE=off` disables the cache. [#54](https://github.com/goesm-dev/goesm/pull/54)
- [docs/concurrency.md](docs/concurrency.md) describes the concurrency model: goroutines run on one thread without preemption. `runtime.Gosched` now also yields to the host's timers and I/O, so a loop that polls with it works. [#57](https://github.com/goesm-dev/goesm/pull/57) [#59](https://github.com/goesm-dev/goesm/pull/59)
- A Promise returned by a `js.FuncOf` callback is passed to JavaScript as it is. [#51](https://github.com/goesm-dev/goesm/pull/51)

### Representation and performance

- Interface methods are on a prototype per type, so V8 inlines interface calls. [#34](https://github.com/goesm-dev/goesm/pull/34)
- A local `[]bool` is backed by bytes. [#35](https://github.com/goesm-dev/goesm/pull/35) [#44](https://github.com/goesm-dev/goesm/pull/44)
- `slices.Sort`, and so `sort.Ints` and `sort.Strings`, sort integers and strings with the engine's sort. [#36](https://github.com/goesm-dev/goesm/pull/36)
- Bounds checks are left out where a loop index is known to be in range. [#37](https://github.com/goesm-dev/goesm/pull/37) [#44](https://github.com/goesm-dev/goesm/pull/44)
- `strings.Builder` builds a string by concatenation, and `strings.Split` and `Join` use the engine's. [#38](https://github.com/goesm-dev/goesm/pull/38)
- Maps with boolean, integer, string and channel keys use the keys directly in a JavaScript Map. [#39](https://github.com/goesm-dev/goesm/pull/39)
- `fmt.Sprintf` of the common verbs is string concatenation, and a call with a constant format is lowered to a concatenation at compile time. [#40](https://github.com/goesm-dev/goesm/pull/40) [#42](https://github.com/goesm-dev/goesm/pull/42) [#50](https://github.com/goesm-dev/goesm/pull/50)
- encoding/json encodes and decodes plain values in one pass, and statically typed `json.Marshal` calls get generated encoders. [#41](https://github.com/goesm-dev/goesm/pull/41) [#42](https://github.com/goesm-dev/goesm/pull/42) [#52](https://github.com/goesm-dev/goesm/pull/52) [#60](https://github.com/goesm-dev/goesm/pull/60)
- A hot int64 or uint64 local is held as two int32 halves instead of a BigInt. `GOESM_SPLIT64=off` turns this off. [#50](https://github.com/goesm-dev/goesm/pull/50)
- ASCII strings that cross the JavaScript boundary are not scanned again, and non-ASCII strings convert faster. [#45](https://github.com/goesm-dev/goesm/pull/45) [#56](https://github.com/goesm-dev/goesm/pull/56)
- Channel operations that complete at once are not awaited, and math/big's word arithmetic is faster. [#62](https://github.com/goesm-dev/goesm/pull/62)
- Code that cannot block stays synchronous next to `iter.Pull` and calls that may block. [#61](https://github.com/goesm-dev/goesm/pull/61)
- bench/ adds cliff kernels, which exercise what Go does fast and a JavaScript translation may not, and a table of each implementation's slowest kernel. [#63](https://github.com/goesm-dev/goesm/pull/63)

### Bundle size

- Package variables whose initializers have no side effects and types that nothing uses are dropped by bundlers. A library that uses only `strings.ToUpper` goes from 93 to 27 KB gzip, and fmt's hello world from 222 to 132 KB gzip. [#43](https://github.com/goesm-dev/goesm/pull/43)

### Fixes

- regexp patterns anchored with `^` and followed by a quantifier, such as `^ab*`, matched nothing. goldmark's GFM task lists work now. [#33](https://github.com/goesm-dev/goesm/pull/33)
- Overwriting an entry of a map with hashed keys keeps the new key, as gc does. [#39](https://github.com/goesm-dev/goesm/pull/39)
- Identifiers named like TypeScript primitives or JavaScript globals, and calls through indexed function values, compile correctly. [#49](https://github.com/goesm-dev/goesm/pull/49)
- Converting a long run of non-ASCII text could throw a RangeError. [#56](https://github.com/goesm-dev/goesm/pull/56)

## v0.0.1-beta.0

Tagged on 2026-10-05. The first tagged version, with every change up to [#32](https://github.com/goesm-dev/goesm/pull/32): [commits](https://github.com/goesm-dev/goesm/commits/v0.0.1-beta.0).

goesm compiles Go packages into native ES modules. The output is TypeScript, one module per Go package, which a bundler, Node.js, Bun or a browser imports as it is. It does not use WebAssembly. This first beta compiles most of the Go language and a large part of the standard library from Go's own source, and its results are checked against native Go.

### Commands

- `goesm emit-ts` writes the TypeScript tree for the host's bundler, and `goesm build` bundles it into an ES module with the embedded esbuild. `-split` writes one module per Go package, and source maps point at the `.go` files. [#1](https://github.com/goesm-dev/goesm/pull/1)
- `-overlay` takes the go command's overlay format, and with `//line` directives, type errors and source maps point at the host file. gosfc uses this for Go blocks in Vue components. [#3](https://github.com/goesm-dev/goesm/pull/3)
- `-toolexec`, also read from `GOFLAGS`, runs tools such as otelc. [#12](https://github.com/goesm-dev/goesm/pull/12)
- `goesm version` prints the module version and the Go version goesm was built with. goesm is installed with `go get -tool` or `go install`; there are no binaries or npm packages. [#4](https://github.com/goesm-dev/goesm/pull/4)

### Language and runtime

- `main` packages run as native Go does under Node.js and Bun: standard output and error, the exit status, Go's `panic:` report with exit status 2, and the deadlock error. `print` and `println` write to standard error in the format of Go's runtime. [#2](https://github.com/goesm-dev/goesm/pull/2) [#6](https://github.com/goesm-dev/goesm/pull/6)
- int64 and uint64 are BigInts and wrap as in Go. int, uint and uintptr stay numbers. Exported functions take and return `bigint` for int64 and uint64. [#7](https://github.com/goesm-dev/goesm/pull/7)
- complex64 and complex128, `new(expr)`, backward `goto`, blocking operations and `defer` and `goto` in range-over-func bodies, local types in generic functions, and `iter.Pull` and `Pull2` work. [#5](https://github.com/goesm-dev/goesm/pull/5) [#10](https://github.com/goesm-dev/goesm/pull/10) [#16](https://github.com/goesm-dev/goesm/pull/16)
- `recover` recovers only when the deferred function calls it directly, as in Go. [#10](https://github.com/goesm-dev/goesm/pull/10)
- Goroutines are async functions on one thread. `sync.Mutex.Lock` is synchronous, so code that only locks does not become async. [#6](https://github.com/goesm-dev/goesm/pull/6)
- `//go:embed`, `//go:linkname` outside the standard library, goroutine-local storage and pointer arithmetic with `unsafe` on field offsets work. [#12](https://github.com/goesm-dev/goesm/pull/12) [#13](https://github.com/goesm-dev/goesm/pull/13)
- A function goesm cannot lower yet becomes a stub that panics when called, instead of failing the build. `goesm build -v` lists the stubs. [#12](https://github.com/goesm-dev/goesm/pull/12)

### Standard library

- reflect is replaced, so fmt, encoding/json and reflect compile from Go's source and give the same results as native Go. [#8](https://github.com/goesm-dev/goesm/pull/8)
- time's timers run on the host's timers. [#9](https://github.com/goesm-dev/goesm/pull/9)
- math/big is exact, so RSA, ECDSA, ECDH, Ed25519 and x509 give the same results as native Go. [#16](https://github.com/goesm-dev/goesm/pull/16)
- crypto in pure Go, crypto/rand, hash/maphash, unique and log/slog work. os uses `node:fs` under Node.js and Bun, os/signal uses `process.on`, and the net/http client uses fetch. [#6](https://github.com/goesm-dev/goesm/pull/6) [#10](https://github.com/goesm-dev/goesm/pull/10) [#12](https://github.com/goesm-dev/goesm/pull/12)
- Programs instrumented by otelc run, and export OTLP/HTTP from Node.js, Bun and browsers. See [docs/otelc.md](docs/otelc.md). [#12](https://github.com/goesm-dev/goesm/pull/12) [#13](https://github.com/goesm-dev/goesm/pull/13)

### Performance

- Struct fields are declared on classes, slice indexing is inline, a `[]byte` is backed by a Uint8Array, interface calls go through the dynamic type's method table at each call site, and numbers are formatted by the engine. [#14](https://github.com/goesm-dev/goesm/pull/14) [#15](https://github.com/goesm-dev/goesm/pull/15) [#17](https://github.com/goesm-dev/goesm/pull/17) [#20](https://github.com/goesm-dev/goesm/pull/20) [#21](https://github.com/goesm-dev/goesm/pull/21) [#23](https://github.com/goesm-dev/goesm/pull/23) [#25](https://github.com/goesm-dev/goesm/pull/25) [#26](https://github.com/goesm-dev/goesm/pull/26) [#32](https://github.com/goesm-dev/goesm/pull/32)
- On the benchmark at [#31](https://github.com/goesm-dev/goesm/pull/31), goesm's geometric mean is 2.6–3.8× native Go, against 2.7–3.4× for Go's WebAssembly port. [#31](https://github.com/goesm-dev/goesm/pull/31)

### Conformance

- Go's own `$GOROOT/test` suite runs through goesm, and 898 of its 961 tests pass. See [docs/conformance.md](docs/conformance.md). [#2](https://github.com/goesm-dev/goesm/pull/2) [#5](https://github.com/goesm-dev/goesm/pull/5) [#10](https://github.com/goesm-dev/goesm/pull/10) [#16](https://github.com/goesm-dev/goesm/pull/16)

### Documentation and tooling

- The README compares goesm with GopherJS, Go's WebAssembly port and TinyGo, and ARCHITECTURE.md describes the compiler. [#1](https://github.com/goesm-dev/goesm/pull/1) [#11](https://github.com/goesm-dev/goesm/pull/11) [#18](https://github.com/goesm-dev/goesm/pull/18) [#19](https://github.com/goesm-dev/goesm/pull/19)
- goesm is licensed under BSD-3-Clause, and `mise.toml` pins the Go, Node.js and Bun versions that development uses. [#4](https://github.com/goesm-dev/goesm/pull/4)
