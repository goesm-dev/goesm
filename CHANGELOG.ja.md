# 変更履歴

[English](CHANGELOG.md)

goesm の各バージョンの変更点を、新しい順に記載します。タグを付けたバージョンはすべて semver の prerelease なので、`go install github.com/goesm-dev/goesm/cmd/goesm@latest` は最新のものを選びます。GitHub の各リリースのノートは、このファイルと [CHANGELOG.md](CHANGELOG.md) の該当する節から作られます。手順は [docs/releasing.ja.md](docs/releasing.ja.md) にあります。

## Unreleased

v0.0.1-beta.9 以降に `main` に入った変更です。差分は [v0.0.1-beta.9...main](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.9...main) で確認できます。

### バンドルサイズ

- `json.Compact`、`json.Indent`、`json.MarshalIndent` は、json v2 のエンコーダーではなく、encoding/json 自身の実装の小さな scanner で整形するようになりました。json v2 のエンコーダーは `encoding/json/jsontext` の全体を持ち込んでいました。JSON の整形だけをするプログラムは minify 後 228 KB から 49 KB (gzip で 62.6 KB から 16.1 KB、`TestBundleSize/jsonindent`) になり、整形は 1.2〜2.5 倍速くなります。connect-go のクライアントは冪等なリクエストの JSON を `Compact` で詰めるので、1 つの Connect サービスのクライアントも 1.29 MB から 1.21 MB (330 KB から 311 KB、`TestUseCaseWebClient`) になります。
- protobuf のメッセージを使うプログラムは、protobuf のランタイムのうち、自分のメッセージが使う部分だけを持つようになりました。1 つの Connect サービスのクライアントは minify 後 1.51 MB から 1.29 MB (gzip で 365 KB から 330 KB、`TestUseCaseWebClient`)、1 つの Connect サービスを動かす Worker は 1.44 MB から 1.21 MB (349 KB から 314 KB、`TestUseCaseWorker`)、メッセージをデコードしてエンコードするプログラムは 780 KB から 542 KB (173 KB から 133 KB、`compare/protomsg`) になります。ランタイムはメッセージの種類を reflection で見分けるので、どのプログラムも、最初の protobuf API のメッセージとその descriptor を導くコード、opaque API、遅延してデコードする field、extension、`dynamicpb` のような別の実装のメッセージ、18 種類の kind の field (単独、optional、リスト、map、extension のそれぞれ) のコードを持っていました。goesm はこれらをプログラムの型と struct tag から探し、使っていないものを除きます (`internal/lower/protouse.go`)。
- 標準エラー出力に書くだけのプログラムが、`internal/poll`、`syscall` のファイル、そのエラー文を伴う `os.File` を残さなくなりました。`http.Get` は minify 後 408 KB から 372 KB (gzip で 117.0 KB から 106.9 KB、`TestBundleSize/httpget`)、1 つの Connect サービスのクライアントは 1.54 MB から 1.50 MB (370 KB から 357 KB)、`log.Printf` と `fmt.Fprintf(os.Stderr, ...)` でログを書くパッケージは 162 KB から 119 KB (48.6 KB から 35.9 KB、`TestBundleSize/logs`) になります。
  - `log` パッケージの標準の logger は、`fmt.Println` が標準出力に書くのと同じく、ホストの標準エラー出力に直接書きます。`log.Writer()` は今までどおり `os.Stderr` を返します。`net/http` もこの logger でログを書きます。
  - `os.Stdout` と `os.Stderr` への `fmt.Fprint`、`Fprintln`、`Fprintf` を、`Print`、`Println`、`Printf` と同じ形に変換します。以前からそうする意図のコードはありましたが、比べる名前を誤っていたため、変換されていませんでした。
  - protobuf の `internal/detrand` は、Node.js と Bun でプログラム自身のファイルを読み、そのハッシュで `protojson` と `prototext` の出力を変えていましたが、これをやめました。出力は、そのようなファイルのないブラウザーと Worker で以前から得られていたものと同じになります。
- `internal/godebug` を goesm 自身の実装に置き換え、設定を `GODEBUG` の文字列から直接読むようにしました。標準ライブラリの実装は、runtime が設定を変えるときのためのキャッシュ、すべての設定の表、goesm にはない呼び出し stack を照合する `internal/bisect` を持ち、URL や cookie を解析するすべてのプログラムに minify 後 16 KB (gzip で 4.7 KB) を加えていました。`http.Get` は 425 KB から 408 KB (gzip で 121.8 KB から 117.0 KB、`TestBundleSize/httpget`)、1 つの Connect サービスのクライアントは 1.56 MB から 1.54 MB (375 KB から 370 KB) になります。一部の呼び出し stack だけを対象にする設定 (`name=value#pattern`) は無効になります。
- `unicode.IsLetter`、`IsUpper`、`IsLower`、`IsMark`、`IsNumber`、`IsPunct`、`IsSymbol`、`IsPrint`、`IsGraphic` は、Go の表の代わりに engine の文字クラス (`\p{L}`) を使い、`SimpleFold` と `ToTitle` は `CaseRanges` の代わりに engine の大文字と小文字の対応を使うようになりました。1 つの Connect サービスのクライアントは minify 後 1.60 MB から 1.56 MB (gzip で 389 KB から 375 KB)、単語に分けて `strings.EqualFold` で比べるパッケージは 71 KB から 26 KB (23.5 KB から 9.6 KB、`TestBundleSize/words`)、Go の regexp の engine を使うパターンは 148 KB から 137 KB (`regexgo`) になります。文字は 256 個ずつ、そのうちの 1 つを初めて調べるときにまとめて分類します。日本語の文章では、`IsLetter` にかかる時間は Node.js で 8 分の 1、Bun で 6 分の 1、`ToLower` は 3 分の 1 と 7 分の 1 になりました。engine の Unicode が Go と同じバージョンであれば (Node.js 26 と Bun 1.4)、結果はすべての符号位置でネイティブの Go と一致します。engine の Unicode より新しい文字は、どのカテゴリにも属しません。
- `goesm emit-ts -parts dir` で、コマンドラインに並べたパッケージの間で分けたモジュールも書き出せるようになりました (`internal/parts`)。各ページが 1 つのプログラムのエントリーになっているアプリのためのものです。バンドラーは 1 つのモジュールを 1 つのチャンクに入れ、goesm は Go のパッケージごとに 1 つのモジュールを書き出すので、これまでは各ページが、共有するパッケージ (標準ライブラリも含む) のうちほかのページだけが使うコードまで読み込んでいました。`-parts` のツリーでは、同じページが使うものを 1 つのモジュールにまとめます。1 つのパッケージを共有する 3 ページのアプリで測ると、価格を合計するページが読み込む minify 後の JavaScript は 365 KB から 189 KB (gzip で 107 KB から 58 KB) になりました。注文を検索するページと集計するページはプログラムのほとんどを使うので、チャンクが 1 つ増えた分だけ 1 % (gzip で 3 %) 大きくなりました。
- reflection に渡ることのない値の method を残さなくなりました。`http.Get` は `big.Int` と X.509 の書式化がなくなり、minify 後 564 KB から 425 KB (gzip で 160 KB から 122 KB、`TestBundleSize/httpget`)、1 つの Connect サービスのクライアントは 1.72 MB から 1.60 MB (424 KB から 390 KB、`TestUseCaseWebClient`)、`html/template` を描画するパッケージは 866 KB から 723 KB (240 KB から 202 KB、`testdata/usecases/ssr`) になりました。fmt と encoding/json は値の中で見つけたものの method を呼びます。これまでは、どれかの interface 値に入る型のすべてを、そこで見つかるかもしれない型とみなしていました。
  - fmt と encoding/json は、`reflect.ValueOf` と同じく値を `any` で受け取ります。そこで reflection が届くのは、`any` に変換する型、値が直接またはほかの interface 型を通して `any` に変換されるか型アサーションされる interface 型に変換する型、それらの値が持つものだけになりました (`internal/lower/storedflow.go`)。`net/http` は `*Transport` を `RoundTripper` に入れ、それを `any` に変換するコードはないので、fmt が TLS の設定の証明書に行き着くことはありません。
  - ジェネリック関数が interface 値に入れる型は、到達できるコードが渡す型引数について、その関数が変換する型です。これまでは、使われない変数や型の宣言にあるものも含めて、すべての型引数を interface 値に入る型とみなしていました。
  - 定数の書式が `%T` で出力する引数と、`reflect.TypeOf(x).String()` の `x` から渡るのは型だけで、値は渡りません。
- 1 つの Connect サービスのクライアントは、minify 後 2.10 MB から 1.72 MB (gzip で 515 KB から 424 KB、`TestUseCaseWebClient`) になりました。リクエストを `fetch` で送るのに、`http.DefaultTransport` の `Proxy` フィールドが持つ `ProxyFromEnvironment` が、国際化ドメイン名の表とともに残っていました。protobuf は古い形で生成されたメッセージの method を `reflect.Value.Call` で呼びます。この呼び出しがあるプログラムでは、reflection がどの関数フィールドも読んで呼べるとみなしていました。`v.MethodByName("M").Call(nil)` や `reflect.Method` の `Func` の呼び出しのように、呼ぶものが必ず reflection で探した method で、引数も reflection で読んだ値でなければ、フィールドの関数を呼ぶとはみなしません。
- 標準ライブラリの関数を reflection だけが struct のフィールドから読み、プログラム自身のフィールドに入れてプログラムが呼ぶ場合に、その関数が残るようになりました。`http.DefaultTransport` の `Proxy` を `reflect.ValueOf(&hooks).Elem().Field(0).Set(v.FieldByName("Proxy"))` で入れて呼ぶと、「was left out as never called」で panic していました。到達するコードが同じ signature の関数値を呼ぶとき、こうした関数は呼ばれるとみなします。
- 使われないパッケージ変数が、ふつうの呼び出しで初期化されていても、標準ライブラリを残さなくなりました。タイムゾーン、時刻、コピーや並べ替えをした slice、書式化したエラー、解析した数値と URL、logger を変数に持つパッケージから、どれも使わない関数を 1 つだけ呼ぶプログラムは、minify 後 305 KB から 15.7 KB (gzip で 89 KB から 6.0 KB、`TestBundleSize/unusedvars`) になります。定数のためだけに `net/http` を import するプログラムは 112 KB から 11.5 KB (gzip で 35 KB から 4.7 KB、`httpstatus`) になります。パッケージの初期化の解析 (`internal/lower/effects.go`) は、これらの初期化子を副作用とみなしていました:
  - block する関数の解析と副作用のない初期化子の解析は、どちらの結果も変わらなくなるまで繰り返します。到達できなくなったコードについては、前の回で分かったことをそのまま使うようになりました。これまでは最初の保守的な結果に戻していたので、ある関数を呼ぶのが初期化子だけのとき、その初期化子を省くと再び副作用があるとみなされ、1 回おきに残っていました。log パッケージの `std` がその例です。`New` は書き込み中も保持される mutex を lock するため、`os.Stderr` と syscall も残っていました。
  - 渡された関数値を呼ぶ関数は、関数リテラルか宣言された関数を渡すとき、未知の副作用ではなくその関数の副作用を持ちます。`strings.ToUpper`、`strings.Fields`、`strings.Map`、`slices.SortFunc` と、プログラム自身の関数が当てはまります。
  - `time.FixedZone`、各部分から作る時刻と解析した時刻、`log.New`、`slices.Concat`、`slices.Clone`、`maps.Clone`、`maps.Keys` などに対する `slices.Sorted` と `slices.Collect`、method を持たない値の `fmt.Sprintf` と `fmt.Errorf`、`url.Parse`、`netip` の解析関数、数値を書式化する native は、結果のほかに効果を持ちません。複合リテラルで宣言し、代入しないパッケージ変数への append は、コピーを作ります。
  - `crypto/internal/fips140/check` は、`GODEBUG` が FIPS 140 モードを求めているかを runtime に尋ねます。これまでは crypto のパッケージを import するすべてのプログラムに、`internal/godebug` が bisect の処理とともに残っていました。
- `//goesm:import` で JavaScript から import するパッケージ変数のうち、型が `js.Value` のものは pure な式で宣言します。使われなければ、バンドラーはその変数を省きます。import 元のモジュールも、それ自身に副作用がなければ省きます。ほかの型への変換は getter など値の側のコードを実行することがあるので、使われなくても残ります。
- 定数のためだけに `net/http` を import するプログラム (switch の中の `http.StatusNotFound`) は minify 後 390 KB から 111 KB (gzip で 114 KB から 35 KB、`TestBundleSize/httpstatus`) に、`http.Get` を呼ぶプログラムは 603 KB から 562 KB (`httpget`) になりました。net/http を import すると、パッケージの初期化の解析が副作用とみなす初期化子が実行され、fmt、math/big、サーバー、X.509、GODEBUG の表がこのようなプログラムすべてに残っていました:
  - `//go:linkname` の提供側は、到達できるコードがそれを引き込む関数を呼ぶときだけ残し、そのシンボルを登録します。net/http は net/textproto の `readMIMEHeader` を引き込み、MIME のパーサーが fmt とともに残っていました。
  - net/http のサーバーは、リクエストを処理する関数を `init` 関数ではなくパッケージ変数の初期化子で runtime に渡します。その変数は `ListenAndServe` が読みます。エントリーのパッケージに `Handler` を返すエクスポートされた関数があるプログラムでは、export のラッパーがその `Handler` から fetch ハンドラーを作るので、初期化子を必ず実行します。
  - JavaScript の値を読むか新しく作る syscall/js の native (`Global`、`Value.Get`、`Type`、`Truthy`、`String`、`FuncOf` など) は、Go の構造体のフィールドを読むのと同じく、解析では副作用を持ちません。net/http の wasm 版の機能の確認がこれらを呼びます。書き込み、呼び出し、`New` はこれまでどおり副作用です。
  - 環境を一度だけ読んで保持する `os.Getenv`、`syscall.Getenv` と GODEBUG の設定の参照 (`internal/godebug.Setting.Value`)、引数だけから結果を計算する strings、strconv、unicode の goesm の native も副作用を持ちません。
  - 解析は、`panic` の呼び出しだけからなるブロックと case、定数に対する switch の実行されることのない節を飛ばします。Go もこれらのコードを生成しません。crypto/x509 の `anyPolicyOID` は panic のメッセージを `fmt.Sprintf` で作り、`os.Stdin` の裏の `os.NewFile` は BSD 向けの `runtime.GOOS` の case でファイルの種類を調べます。初期化子が作ったチャネルを閉じることも副作用ではなくなりました (context の `closedchan`)。

- net/http 以外のどの package も Transport に `net.Dialer` のものか `net.Dial` 以外の dialer を与えないプログラムでは、`net/http` のクライアントは TLS、HTTP/2、X.509、楕円曲線を含む Transport 自身の接続処理を出力せず、すべてのリクエストを `fetch` で送るようになりました。アイドル接続のプールが渡す接続を dial する処理と、dial のときだけ呼ぶ `DefaultTransport` の `Proxy` (`ProxyFromEnvironment`) も同じく出力しません。`http.Get` を呼ぶパッケージは minify 後 2.6 MB から 603 KB (gzip で 757 KB から 167 KB、`TestBundleSize/httpget`) に、`compare/rpc` の Connect クライアントは gzip で 951 KiB から 395 KiB になりました。それでも自身の接続処理が必要になる Transport は error を返します。local address、resolver、control 関数のいずれかを設定した `net.Dialer` を持つ Transport と、`fetch` のない host 上の Transport がこれにあたります。JavaScript の host ではどちらも dial に失敗するだけでした。
- 有効な定数パターンの `regexp.MustCompile` か `regexp.Compile` で初期化するパッケージ変数は、ほかの副作用のない初期化子と同じく、使われなければ初期化子ごと出力しないようになりました。このような変数を持つパッケージを import するだけで、Go のパーサーとエンジンを含む regexp がバンドルに残っていました (`TestBundleSize/unusedre` で minify 後 118 KB から 10 KB)。
- 文字列、真偽値、数値に対する verb だけからなる定数の書式の `fmt.Sprintf` と `fmt.Errorf` は、JavaScript と書式が異なる値 (2^53 を超える `int`、`toFixed` が strconv と異なる書式にする浮動小数点数) のために `reflect` を含む fmt の printer を残さなくなりました。それらの値は runtime が fmt と同じく書式化します。`Sprintf("%s has %d items", ...)` を呼ぶパッケージは gzip で 34.8 KB から 11.2 KB になりました。
- `encoding/json`（runtime のデコーダーが返すエラーの作り方）、`reflect`（同じエラーのための `TypeOf`）、`net/netip`（`unique.Make`）、`internal/godebug`（更新関数。設定を初めて調べるときに runtime に渡すようになりました）、`syscall`（ホストの `fs`、`process`、`path` と `open` のフラグ）の初期化は、これらのパッケージを import していても初期化したものを使わないプログラムでは実行しなくなりました。`encoding/json` と `net/url` を使うパッケージを import し、どちらも要らない関数だけを呼ぶパッケージは、minify 後 28.3 KB から 10.3 KB になります (`testdata/bundlesize/unusedinit`)。`time` だけを使うパッケージ (`timeonly`) は 33.1 KB から 26.5 KB になります。
- 複合リテラルか代入で構造体の関数フィールドに入れる標準ライブラリの関数は、到達できるコードがそのフィールドを呼ばず読みもしないとき、出力しないようになりました。そのフィールドの値は呼ばれることがありません。
- vendor された `golang.org/x/net/idna` の `ToASCII` は、`net/http` が ASCII でない host に対して呼びます。この関数は Punycode プロファイルで符号化し、ほかのプロファイルの対応付けと検証を通らないようになりました。これまでは HTTP クライアントを持つすべてのプログラムに IDNA と bidi の表 (minify 後約 140 KB) が残っていました。Punycode プロファイルは対応付けも検証もしないので、結果は変わりません。
- `crypto/rand.Read` は、FIPS 140 の CTR_DRBG を通らずにホストの乱数源から読みます。これまでは乱数を読むすべてのプログラムに AES が残っていました。goesm のプログラムでは FIPS 140 モードを有効にできず、Go も FIPS 140 モードの外では OS から読みます。
- export が `any` などの interface 型の値を返すか受け取るパッケージは、JavaScript が呼べるメソッドを、JavaScript に渡る interface 型の値に入る型についてだけ残すようになりました。JavaScript に渡る interface 型は、export の型、export する関数が別の interface 型に変換する型、プログラム自身のパッケージがそのどれかに変換する型と、それらに変換する値の中にある interface 型 (`any` に入れた `[]Value` など) です。これまでは、プログラムのパッケージがポインタを入れる別の interface 型の値 (Connect の `HTTPClient` としての `*http.Client` など) があると、その型のメソッドがすべて残っていました。`TestBundleSize/ifacehandle` は minify 後 121 KB から 26 KB になりました。
- 条件が定数で実行されることのない `if` 文の分岐 (`const debug = false; if debug { ... }`) は、Go がその分岐のコードを生成しないのと同じく出力しないようになりました。分岐の中の呼び出しは、呼び出し先を残さなくなりました。

### 性能

- 実行時に作るパターンも、コンパイル時に分かるパターンと同じく、エンジンの RegExp で照合します。`regexp.Compile` は Go のパーサーでパターンを解析し、RegExp が同じ一致を返す場合に変換します。そうでない場合と、安全かどうかをすぐに判断できない場合は、これまでどおり Go のエンジン用にコンパイルします。このようなパターン 3 個を 200 行の短い文字列と 50 回照合する時間は、Node.js で 55 ms が 1.7 ms に、Bun で 65 ms が 1.6 ms になります。手書きの JavaScript では 0.8 ms と 0.7 ms です。Node.js の `FindStringSubmatch` は 64 ms が 2.3 ms に、`ReplaceAllString` は 52 ms が 2.2 ms になります。`Compile` 自体は最大で 2 µs 長くかかり、短いパターンで 6.5 µs です。`\d+x` のように RegExp では線形時間を超えるパターンは、4 KB までの文字列を RegExp で、それより長い文字列を Go のエンジンで照合します。そのため、利用者からパターンを受け取るプログラムでも時間の上限が保たれます。`^(\w+,)+$` のように 1 文字より長いものを繰り返すパターンは、RegExp のスタックがあふれない長さまでを RegExp で照合します。このパターンでは 220 KB までです。この変換は regexp の one-pass エンジンを置き換えます。このエンジンが照合していたのは、ほとんどが RegExp に変換されるようになったパターンです。実行時に作るパターンを使うパッケージは gzip 後で 73.5 KB が 75.8 KB に増え、Go のエンジンを使う定数のパターンを持つパッケージは 39.6 KB が 36.3 KB に減ります。
- gosfc のようなテンプレートのブリッジは、Go を呼ぶたびにコンポーネントの状態を変換し直します。その際、変わっていないものの分のオブジェクトを作らずに済むようになりました（`runtime/src/jsabi.ts`）。`goToJSAgain` は、スライス、マップ、構造体を、前に変換した結果と比べながら変換します。等しければ前のオブジェクトをそのまま返し、配列の要素は、位置が動いていても前のものを使います。`copies` は、その型をこの方法で変換できるかどうかを返します。スライスを 1 つずつ持つ構造体 200 個のスライスなら、`goToJS` は 401 個、39 KB のオブジェクトを作りますが、`goToJSAgain` は変わっていなければ 1 つも作りません。
- `callGoFunc` に、結果を変換する関数を渡せます。Go の値のメソッドは `callGoMethod` で呼べます。構造体がどう渡るかを型ごとに一度だけ調べるので、構造体 200 個のスライスの変換は、Node.js で約 6 分の 1 短くなります。
- 文字列の中を探す・置換する・分割する `regexp.Regexp` のメソッドは、パターンがエンジンの RegExp で照合される場合、文字列全体に対して RegExp を 1 回だけ実行します。`ReplaceAllString` はテンプレートを変換した `String.prototype.replace`、`FindAllString` は `match`、`Split` は `split`、`MatchString` は `test` になります。これまでは一致ごとに RegExp を呼び、その範囲の slice を作り、部分を `[]byte` に append していました。ASCII 文字だけに一致するパターンは Go の文字列をそのまま照合するので、ほかの文字を含む文字列もデコードしません。3 KB のテキストの各単語を括弧で囲むことを 60 回繰り返す処理は、Node.js で 13.1 ms が 2.1 ms に、Bun で 12.2 ms が 1.5 ms になります。12,000 行の `FindStringSubmatch` は 7.1 ms が 1.2 ms に、5.0 ms が 0.9 ms になり、テキストの単語の `FindAllString` は 4.9 ms が 0.7 ms に、5.0 ms が 0.9 ms になります。どれも手書きの JavaScript とほぼ同じ時間です。パターンを `MatchString` で照合するパッケージは、minify 後で 23.1 KB が 20.5 KB になります。
- プログラムの起動が速くなった。型の基底型（フィールドや要素の型など）とメソッド表は、読み込み時にすべての型について作るのではなく、リフレクション、インターフェースへの型アサーション、`fmt` などが最初に参照したときに作る。connect-go のサーバーと protobuf を使うプログラムは約 500 個の型と 2,000 個のメソッドを宣言するが、起動と最初のリクエストの処理で参照するのは 33 個である。このようなサーバー（`compare/rpcserver`。新しい `compare/js/start.mjs` で計測）の新しいプロセスが最初のリクエストに応答するまでの時間は、Node.js で 181 ms から 164 ms、Bun で 169 ms から 129 ms になった。このうちモジュールの読み込みは、125 ms から 92 ms、132 ms から 102 ms になった。この仕組みにより、小さいプログラムは gzip で 0.3 KB 大きくなる。
- `x = append(x, v)` が作り、ほかから参照されていない slice は、構造体の slice と同じように、バイト以外のすべての要素の型で、配列をコピーせずに伸びます (`testdata/programs/growinplace`)。JavaScript の配列に push するのと同じ動きです。append した slice の配列は最後の要素で終わるので、残りの容量をゼロ値で埋めることもなくなりました。3 つの整数を新しい slice に集めることを 100,000 回繰り返す処理は、Node.js で 16.9 ms が 5.4 ms に、Bun で 10.6 ms が 1.6 ms になります。100 個の文字列の append を 3,000 回繰り返す処理は 4.8 ms が 2.0 ms に、5.0 ms が 2.7 ms になり、1,000 個の構造体の append を 300 回繰り返す処理は 3.5 ms が 2.9 ms に、10.9 ms が 4.9 ms になります。
- 戻り値として、または `any` に入って JavaScript に渡る Go の関数は、クロージャー 2 つと `WeakMap` のエントリーではなく、クロージャー 1 つで包みます。引数が 1 つ以下の関数は、引数の配列を作らずに呼びます。`any` に入った `*Box[int]` のように、渡るときにメソッドを付けるハンドルは、メソッドごとの包みを持つ代わりに、同じ型のハンドルとメソッドを共有します。ページのコンポーネント 1 つにあたるもの（ルックアップ関数と、それを通して取り出した関数 3 つ、ハンドル 1 つ）の準備は、Node.js で 12.2 µs から 1.3 µs に、Bun で 6.3 µs から 1.6 µs に、使うメモリーは 3.3 KB から 1.4 KB になりました。これが 10,000 個あるときのフル GC は Node.js で 31 ms から 9 ms に、`func(string) string` の呼び出しは 41 ns から 23 ns に（Bun では 79 ns から 35 ns に）なりました。
- 構造体と配列を slice に append するときのコピーが減ります (`testdata/programs/structmoves`)。`x = append(x, v)` が作り、ほかから参照されていない slice は、要素をコピーせずに伸びます。これまでは、大きな slice になるまでに各要素を 4〜5 回コピーしていました。ループの中で値を詰めて最後に `append` する変数のように、ローカルの構造体や配列の変数の最後の使用では、値をコピーせずに渡します。値全体を使う range 変数は、使うところでだけコピーするので、一部の要素だけを残すループはほかの要素をコピーしません。2 つの整数の構造体を 1,000 個 append することを 300 回繰り返す処理は、Node.js で 6.7 ms が 3.6 ms に、Bun で 22.5 ms が 9.8 ms になります。1,000 個の構造体から一部を選ぶことを 200 回繰り返す処理は、Node.js で 5.8 ms が 3.6 ms に、Bun で 13.4 ms が 7.7 ms になります。
- ローカルの slice 変数とエクスポートされない slice のフィールドの `x = x[i:j]`（スタックやキューの pop）は、ほかに header を持つものがない間、`x = append(x, ...)` と同じように、新しい header を作らずその場で header を変えます。構造体と配列の slice も、その場で追加と切り詰めをします (`testdata/programs/resliceinplace`)。`q = q[1:]` で先頭を取り出して append することを 200,000 回繰り返すキューは、Node.js で 4.2 ms が 3.1 ms に、Bun で 4.3 ms が 3.1 ms になります。トークンごとに構造体を append する字句解析は、Node.js で 1.8 ms が 1.4 ms に、Bun で 2.9 ms が 2.1 ms になります。
- 構造体・配列・インターフェースをキーにする map は、フィールドごとに文字列を作らずにキーをハッシュします。点のような 2 つの整数の構造体は、どちらも 2^25 未満なら 1 つの数値になります。フィールドが 1 つの構造体はそのフィールドの値、`[32]byte` のようなダイジェストはバイト列の文字列、`any` のキーに入った `string`・`int`・`bool` は値そのものになり、その他の構造体と配列はフィールドをつないだ 1 つの文字列になります。検索、`ok` 付きの検索、`delete` はキーをコピーしません。ポインタをキーにする map は、文字列をキーにする map と同じく値を直接持ちます。キーだけの `range` は、要素ごとの配列を作りません (`testdata/programs/mapkeys`)。`map[point]bool` で格子の上を 30,000 歩進む処理は、Node.js で 34 ms が 2.7 ms に、Bun で 24 ms が 2.1 ms になります。`map[any]int` の 40,000 回の更新は、Node.js で 20 ms が 1.9 ms に、Bun で 18 ms が 1.6 ms になります。`map[string]struct{}` のキーの `range` は、Node.js で 1.3 ms が 0.54 ms に、Bun で 1.7 ms が 0.55 ms になります。
- `strings.Trim`・`TrimLeft`・`TrimRight`・`IndexAny`・`ContainsAny`・`LastIndexAny` は、呼び出しのたびに 256 個の真偽値の表を JavaScript の配列として作ることをやめました。文字列の端のバイトを cutset の中から探し、`IndexAny` は集合から作った RegExp で検索して、その RegExp を次の呼び出しのために残します。ASCII 文字列の `Fields` はエンジンの `match`、`Repeat` はエンジンの `repeat` になり、`FieldsFunc` は見つけた順に文字列を切り出し、`EqualFold` は ASCII をランタイムで比較します (`testdata/programs/stringsets`)。30 バイトの行 200 本に対する `ContainsAny` と `IndexAny` は、Node.js で 308 µs が 14 µs に、Bun で 356 µs が 17 µs になります。各行を 4 通りに切り詰める処理は、Node.js で 675 µs が 101 µs に、Bun で 525 µs が 73 µs になります。文字列を切り詰めるだけのパッケージは、minify 後で 17.9 KB が 12.1 KB になります。
- connect-go が呼び出しごとの JSON の読み書きに使う `protojson.Marshal` と `Unmarshal` (`google.golang.org/protobuf/encoding/protojson`) は、生成されたメッセージのプロパティを runtime で直接読み書きするようになりました (`runtime/src/protojson.ts`)。これまで通っていた protoreflect では、記述子、`protoreflect.Value`、オフセットから計算するポインターのために 10〜30 倍の時間がかかっていました。10〜50 件のタスクのリスト 20 個を読み、さらに読んで書き直す処理 (`compare/protojsonmsg`) は、Node.js で 31 ms から 1.6 ms、Bun で 37 ms から 1.8 ms になりました。@bufbuild/protobuf は 2.7 ms と 2.3 ms です。50 件の注文を JSON で返す connect-go のハンドラーは、Node.js で 7.2 ms から 0.78 ms、Bun で 8.8 ms から 1.4 ms になりました。protojson を含むバンドルは gzip で 8 KB 大きくなります。
  - `Any`、拡張、required フィールド、opaque API のメッセージ、インデント付きの出力と、すべてのエラーは最初から protojson 自身のコードが処理するので、結果もエラーも変わりません。`testdata/usecases/libs/protojsonkinds` が、すべての種類のフィールドを持つランダムなメッセージと、ランダムな位置を壊した JSON で native Go と比べます。
  - モジュールのパッケージに対するパッチは、すべてまとめて適用するか、1 つも適用しないかのどちらかになりました。置き換える関数の signature と、パッチが頼る名前 (`//goesm:requires`) もモジュールのファイルと照合するので、別の版の protobuf はその版のソースからコンパイルされます。モジュールのパッチは宣言と native を追加できます。
- `strings.Index`・`LastIndex`・`Count`・`Replace`・`ReplaceAll`・`HasPrefix`・`HasSuffix` と、これらを使って探す `Contains`・`Cut`・`IndexRune`・`SplitN`・`TrimPrefix` などは、エンジンの `indexOf`・`lastIndexOf`・`replaceAll`・`startsWith`・`endsWith` を使います。Go の文字列のコードユニットはそのバイトなので、同じバイトが同じ位置で見つかります。これまでは Go の本体が JavaScript で先頭のバイトを探してから Rabin-Karp のハッシュに切り替え、比較のたびに部分文字列を作っていました (`testdata/programs/strfuncs`)。40 バイトのテキストから 400 個のキーをそれぞれ探す処理は、Node.js で 37 µs が 20 µs に、Bun で 49 µs が 15 µs になります。
- 値をコピーしない型への型アサーション（`v.(float64)` や `s, ok := v.(string)`。complex 以外の基本型、ポインター、スライス、マップ、チャネル、関数）は、ランタイムの汎用の `typeIs` と `copy`、型のゼロ値の関数を呼ばずに、動的な型をその型と比べます。このような値を持つマップの読み出し（`m[k]`、`v, ok := m[k]`、`m[k] += x`）は、ゼロ値を作る関数の代わりにゼロ値そのものを受け取ります（`testdata/programs/assertplain`）。復号した文書の 400 個のレイヤーを `map[string]any` の添字と comma-ok のアサーションで読む処理は、Node.js で 0.28〜0.30 ms から 0.19〜0.20 ms に、Bun で 0.36〜0.38 ms から 0.32〜0.35 ms になりました。ネイティブの Go は 0.17 ms です。
- `float64` に対する、書式 `'f'`・最短の桁（精度 -1）の `strconv.FormatFloat` と `AppendFloat` は、1e-6 以上 1e21 未満の数では、エンジン自身の数の書式をそのまま返します。この範囲では桁が同じで、指数も付きません。これまでは桁をいったん分解して組み立て直していました（`testdata/programs/floatconv`）。20,000 個の数を追加する処理は、Node.js で 4.8〜5.2 ms から 1.26〜1.32 ms に、Bun で 8.2〜9.2 ms から 1.06〜1.30 ms になりました。ネイティブの Go は 0.61 ms です。
- nil の空インターフェース・`map[string]any`・`[]any` への `json.Unmarshal` は、テキストを JavaScript で走査する代わりに、エンジンの `JSON.parse` で読み、その結果を Go の値に変換します。引数の `[]byte` は、先に Go の文字列を作らずにバイトから復号します。不正な UTF-8、範囲外の数、100 段より深い入れ子、構文エラーは、これまでどおり 1 パスの復号器と Go のコードに回ります。オブジェクトで名前が繰り返されたテキストも同じです。変換は作った文字列の数をテキストの引用符の数と比べて、これを見分けます。`JSON.parse` は最後より前の値を捨てますが、Go はその中の範囲外の数や深すぎる入れ子をエラーにします。また、lone surrogate だけが違う名前は同じ Go の文字列になり、`JSON.parse` の名前の順では違う値が残ります（`testdata/programs/jsonuntyped`）。エディターのような 106 KB の JSON を `any` に復号する時間は、Node.js で 0.99〜1.04 ms から 0.81〜0.87 ms に、Bun で 1.24〜1.27 ms から 0.95〜0.98 ms になりました。テキストにエスケープした引用符があるときは 0.85〜0.90 ms と 1.09〜1.11 ms です。ネイティブの Go は 1.6 ms です。
- `json.Encoder` の `Encode` は、`json.Marshal` と同じく単純な型の値をランタイムで符号化し、`SetEscapeHTML` と `SetIndent` に従います。Go 1.27 では json v2 を通り、そのオプションは `uint64` のフラグ、つまり goesm では BigInt でした。文字列の構造体・構造体のスライス・ポインターを持つ値を 1,000 回符号化すると、Node で 33 → 6.4 ms、Bun で 49 → 7.4 ms、`SetEscapeHTML(false)` では 28 → 4.5 ms と 45 → 4.6 ms になります。それ以外の値（`MarshalJSON` メソッド、チャネルなど）は Go と同じく json v2 で符号化します（`testdata/programs/jsonencoder`）。
- ローカルの slice 変数の `x = append(x, ...)` は、ほかの変数がその変数の slice header を持っていない間、その場で追加します。容量に収まれば要素を書き込んで header の長さを増やし、append のたびに新しい header を作ることはしません。対象は、関数リテラルから参照されず、アドレスも取られない変数です。変数の隣のフラグは変数への append で立ち、ほかの代入と、header をコピーしうるすべての使い方 (関数に渡す、格納する、interface に変換する) で下ります。そのあとの append はこれまでどおり新しい header を作ります。構造体型のエクスポートされない slice のフィールド (バイト列を書くメソッドの `w.b = append(w.b, c)` など) も、同じようにその場で追加します。フラグは構造体のプロパティです。対象は、パッケージがそのフィールドを、関数リテラルから参照されないポインタ型のローカル変数と引数から直接だけ選択し、追加する値を関数呼び出しなしで計算するフィールドです。構造体のコピーは自分の header を持ちます (`testdata/programs/appendinplace`)。容量を超えた slice は穴のない配列にコピーします。23 KB の文字列を 1 バイトずつエスケープして `[]byte` にする処理は Node.js で 250 µs から 140 µs、Bun で 205 µs から 160 µs に、書き込み用の構造体のメソッドで 61 KB の JSON を書く処理は 530 µs から 400 µs、660 µs から 430 µs に、nil の slice に 20,000 個の `int` を追加する処理は 420 µs から 315 µs、930 µs から 260 µs になりました。
- `[]rune(s)`、`for i, r := range s`、fmt の幅の計算は、rune をメモリを確保せずに復号します。runtime の復号関数は ASCII でない rune ごとに新しい `[rune, width]` 配列を返し、`range` のループはそれを分割代入していました。`string(runes)` はすべての rune の UTF-8 のバイトを書き、`[]byte` の変換と同じくエンジンの UTF-16 デコーダーで一定の長さずつ文字列にします。これまでは rune ごとに文字列を連結していました。各行に ASCII でない rune が少しある 13 KB のテキストで (`testdata/programs/runeconv` は不正な UTF-8 に対する結果を Go と比べます)、`[]rune(s)` は Node.js で 165 µs から 80 µs、Bun で 190 µs から 44 µs に、`string(runes)` は 118 µs から 56〜80 µs、215 µs から 75 µs に、`range` は 110 µs から 34 µs、135 µs から 30 µs になりました。
- goesm が Go のエンジンに任せるパターンでブロックする RuneReader を検索するプログラムでも、`regexp.Regexp` のほかのメソッドは同期関数のままです。`Compile`、`MustCompile` と、文字列とバイトスライスに対する `Match`、`Find`、`Replace`、`Split` のメソッドがこれにあたります。Go のエンジンは入力を interface を通して読み、その `step` メソッドはこのような RuneReader に対してブロックします。そのため、このような検索が 1 つあると、RegExp で照合するパターンの検索も含めてプログラムのすべての検索が async になり、それらを呼ぶ関数もすべて async になっていました。regexp の patch は文字列とバイトスライスに対しては具体的な型の入力でエンジンを呼び、goesm はその呼び出しに同期版の複製を使います。RuneReader を読むのは `MatchReader`、`FindReaderIndex`、`FindReaderSubmatchIndex` だけです (`testdata/programs/regexpwait`)。
- 曖昧さの後に、幅のないアサーションなしで一致を終えられる状態しか続かないパターンは、RegExp に変換するようになりました。バックトラックする照合器が最初に試す分け方が成功するからです。数字の並びを `\d+` と `\d*` に分けることができ、数字で始まる `-?\d+\.?\d*` は、これまで Go のエンジンを残していました。
- `protojson.Unmarshal` (`google.golang.org/protobuf/encoding/protojson`) の処理時間が入力の大きさに比例するようになりました。このデコーダーは、文字列の終わりを探すたびに入力の残りを `unsafe.String` で文字列に変換していました。JavaScript の文字列はバイト配列とメモリを共有できないため、goesm ではこの変換で残りのバイトがコピーされ、デコードに入力の長さの 2 乗に比例する時間がかかっていました。goesm は、この関数を宣言している版のモジュールに対して、バイトを直接走査するようデコーダーのこの関数にパッチを当てます (`internal/natives/patch/google.golang.org/protobuf`)。16,000 個の文字列からなる 277 KB の配列のデコードは、Node.js で 570 ms から 239 ms になりました。モジュールのパッケージに対するパッチは、置き換える宣言をすべて持つファイルにだけ当たります (`TestModulePatch`)。そのため、別の版のモジュールはその版のソースからコンパイルされます (`testdata/usecases/libs/protojson`)。
- 構造体型の関数フィールドと関数の仮引数のうち、既知の関数 (宣言された関数か関数リテラル) だけを持つものを通した呼び出しは、それらの関数のどれかがブロックするときだけブロックします。このような変数の呼び出しはすでにそうなっていました。`sync.Pool` の `Get` は `New` を呼びますが、どれかのプールの `New` がブロックしない限り同期関数のままです。呼び出し元がブロックしない関数だけを渡す関数は、同じシグネチャの別の関数値がブロックしても同期関数のままです。到達できるコードが呼ばない関数 (goesm はスタブとして出力します) と、定数の条件で実行されない分岐は、呼び出し元を async にしなくなりました (`testdata/programs/funcfields`)。`reflect.Value.Set` を呼ぶプログラムで、reflection がポインタを通して到達する構造体のエクスポートされたフィールドは、reflection が値を入れられるフィールドです。このフィールドは、reflection がそこで得られる関数値も持つものとして扱います。Go のコードがインターフェース値に入れる関数値と、reflection が到達する同じ型のフィールドの関数値です (`testdata/programs/reflectset`、`reflectcopy`)。
- `int64` と `uint64` の演算を、2 つの int32 に分けて計算する箇所が大きく増えました。BigInt の演算が遅い Bun で特に速くなります。goesm は、関数の中の 64-bit の変数、演算、型変換のそれぞれについて、BigInt で計算するか 2 分割で計算するかを、演算のコストと 2 つの形の間の変換のコストから、ループの深さと、その関数がループの中から呼ばれるかどうかで重みを付けて選びます（`internal/lower/pairflow.go`、`hot.go`）。これまでは、ループの中で多く演算するローカル変数だけを分割していました。除算、比較、変数でのシフト、`min` と `max`、ほかの整数や浮動小数点数との変換、`math.Float64bits`、`math/bits` の 64-bit の関数も 2 分割で計算し、2 つの形の間の変換にかかる時間は 3 分の 1 から 20 分の 1 になりました。Bun では、`hash/crc64` が 3.5 倍、`strconv.FormatInt` と `ParseInt` が 2.7 倍、べき剰余と、`bits.Mul64` と `bits.Add64` を使う計算が 5 倍、varint のデコードが 3.5 倍速くなりました。Node.js でも、これらは 1.3〜3.4 倍速くなりました。64-bit 整数の典型的な使い方 27 種類のループのうち、Bun で遅くなったものはありません。Node.js では、小さな乱数生成器の結果を足すだけのループ 1 つが、1 回あたり 0.8 ns 遅くなりました。
- 関数の変数かフィールドに入れた具体型のメソッド値とメソッド式 (`h := hooks{onMove: c.add}`) は、そのメソッドを持つものとして扱います。それを通した呼び出しは、そのメソッドがブロックするときだけブロックします。これまでは呼び出し元が async になっていました。interface 型のメソッド値と、mutex の `Lock` と `RLock` のメソッド値は、これまでどおり未知の関数を持つものとして扱います (`testdata/programs/methodvalues`)。
- 待つ関数を、自身の parameter、フィールド、結果を通して呼ぶコードにだけ渡すプログラムで、同じ型のほかの関数値の呼び出しが async にならない場面が増えました (`internal/lower/funcvars.go`、`testdata/programs/callbacks`)。待つ `save` を呼ぶ `time.AfterFunc(d, func() { save() })` があると、observer、cleanup、effect の一覧のような未知の `func()` の呼び出しがすべて待つようになっていました。Go のタイマーは、この関数を callback に渡す `any` に入れるためです。goesm のタイマーは関数を `func()` のまま持つようになりました。解析は、ほかの呼び出し元が未知の関数を渡す parameter、reflection が届かない exported なフィールド、複数の値を返す呼び出しのそれぞれの結果、呼び出しが返す関数をその場で呼ぶ `f(x)()` についても、渡された関数を追跡します。タイマーで保存するプログラムで 10 個の observer を 200,000 回呼ぶ時間は、Node.js で 99〜187 ms から 42〜62 ms、Bun で 107〜190 ms から 10〜27 ms になりました。
- `math.Mod`、`Max`、`Min`、`Frexp`、`Ldexp`、`Modf` を native にし、`Sin`、`Cos`、`Tan`、`Sincos` は八分円の番号を `int` で持つようにしました。Go の本体は浮動小数点数を BigInt である `uint64` で分解していました。
- MD5・SHA-1・SHA-2・HMAC・PBKDF2 を、`node:crypto` があるホスト (Node.js、Bun、Deno、workerd) ではその実装で、ブラウザなどそれ以外では int32 で計算するランタイムの関数で求めるようにしました (`runtime/src/hash.ts`、`testdata/programs/hashes`)。`node:crypto` の読み込みには 3〜5 ms かかるので、プログラムが最初に計算する 512 KiB にはランタイムの関数を使い、少ししか計算しないプログラムでは読み込みません。64 KB の SHA-256 は、Node.js で 0.91 ms から 0.045 ms に、Bun で 0.90 ms から 0.042 ms になりました。SHA-512 は 31 ms から 0.10 ms に、84 ms から 0.11 ms になりました。どちらもネイティブの Go と同じ時間です。新しい鍵での 96 バイトの HMAC-SHA256 は 7.8 µs から 2.7 µs に、9.6 µs から 2.3 µs に、1000 回反復の PBKDF2 は 9.1 ms から 0.17 ms に、19 ms から 0.16 ms になりました。`node:crypto` がない場合は、Node.js で 64 KB の SHA-256 が 0.41 ms、SHA-512 が 0.78 ms、PBKDF2 が 0.98 ms です。
- AES の CBC・CTR・GCM モードを、約 100 バイトを超えるメッセージではホストの `node:crypto` で、それより短いメッセージとブラウザでは表を int32 で引くランタイムの関数で計算するようにしました (`runtime/src/aes.ts`、`testdata/programs/aesmodes`)。これまでは Go の汎用のコードを使い、GCM のハッシュを BigInt で計算していました。64 KB を AES-256-GCM で暗号化する時間は、Node.js で 24 ms から 0.04 ms に、Bun で 80 ms から 0.05 ms になり、native Go と同程度です。ホストの実装がない場合は 1.4 ms と 0.9 ms です。96 バイトでは 45 µs から 2.5 µs に、170 µs から 1.3 µs になりました。
- `compress/flate` が、入力がメモリーにある reader からブロックのシンボルをまとめて復号するようにしました (`runtime/src/flate.ts`、`testdata/programs/inflate`)。対象は `bufio.Reader`、`bytes.Reader`、`bytes.Buffer`、`strings.Reader` で、`ReadByte` を持たない reader の入力も `bufio.Reader` を通ります。reader を読み終える位置は Go と同じです。CRC-32 と Adler-32 はランタイムの関数で計算します。64 KB の JSON を `compress/gzip` で展開する時間は、Node.js で 0.85 ms から 0.22 ms に、Bun で 0.88 ms から 0.37 ms になりました。64 KB の CRC-32 は 270 µs から 56 µs に、182 µs から 43 µs になりました。
- 32 bit 以下の整数の演算を、エンジンがレジスターで計算できる int32 のまま行うようにしました。式は 2^32 を法として計算し、型の範囲に直すのは式の最後に 1 回だけで、それも結果が範囲を外れうる場合に限ります。主にこのような式で使う `uint32` のローカル変数は、同じビットの int32 で持ちます (`internal/lower/int32.go`)。これまでは演算のたびに `>>> 0` を付けており、JavaScriptCore はその結果のうち 2^31 以上のものを float64 で持っていました。64 KB のハッシュにかかる時間は、Bun では SHA-256 が 5.6 ms から 0.90 ms、SHA-1 が 23 ms から 0.88 ms、MD5 が 18 ms から 0.28 ms になりました。Node.js では SHA-256 が 1.24 ms から 0.91 ms、SHA-1 が 0.92 ms から 0.58 ms、MD5 が 0.53 ms から 0.48 ms になりました。
- Keccak-f[1600] (SHA-3、SHAKE、ML-KEM、ML-DSA) はレーンを 32 ビットの半分ずつで、ML-DSA の体の演算は積を 16 ビットの半分ずつで計算し、BigInt を使わなくなりました。ML-DSA-65 の JWT の発行と検証は Bun で 46 ms になり、@noble/post-quantum と同じです (`compare/pqjwt`)。
- 呼び出し先が宣言された同期関数で、仮引数を変更せず、アドレスを取らず、保持もしないとき、構造体と配列の引数をコピーせずに渡します。ただし、引数がほかから到達できないローカル変数であるか、呼び出し先がメモリに書き込まない場合に限ります。ポインタ、クロージャ、go 文、defer 文のいずれからも到達できない構造体と配列のローカル変数と名前付き戻り値は、コピーせずに返します。
- バイトスライスどうしの `string(a) == string(b)` (`bytes.Equal` の本体) と `string(a) == "ascii"` は、文字列を作らずにバイトを比べます。`encoding/binary` と `internal/byteorder` の 64 ビットの読み書きは 32 ビットの半分 2 つから値を組み立て、読み込みの BigInt 演算は 15 回から 3 回になりました。
- RegExp への翻訳が断るパターンや実行時に与えるパターンもコンパイルするプログラム、`RuneReader` から照合するプログラム、`Longest` を使うプログラムでも、翻訳したパターンはその RegExp で照合します。これまではそのようなパターンが 1 つあると、プログラムのすべてのパターンが Go のエンジンを使っていました。翻訳したパターンは、`RuneReader` からの照合か最左最長の照合を初めてするときに、Go のエンジン向けにコンパイルします (`testdata/programs/regexpmixed`)。
- 貪欲な `x*` と `x+` は、`x` が空文字列に最後の選択肢としてだけ一致し、キャプチャも幅のないアサーションも持たないとき、`x` から空文字列を除いた `y` の `y*` として RegExp に翻訳します。空白か改行に 1 つずつ一致する goldmark の `(?:[ \t]|(?:\r\n|\n){0,1})*` は `(?:[ \t]|\r\n|\n)*` になります。
- Go の regexp のエンジンは、位置の前後のルーン (`lazyFlag`) を `uint64` の BigInt ではなく Number で持ちます。スライスの `&a[i] == &b[j]` は、ポインタを作らずに配列とオフセットを比べます。NFA は照合の各ステップでこの比較をしていました。goldmark の生の HTML のパターンを `RuneReader` から照合する時間は、Node で 1 回 180 µs から 150 µs になりました。
- interface をキーにする map は、ポインタかチャネルを持つキーを、アクセスのたびにシリアライズせず、そのオブジェクトで登録します (`sync.Map`、`reflect.Type` をキーにするキャッシュ)。
- `crypto/rsa` は、PKCS #1 v1.5 と PSS の署名の検証で公開指数のべき乗を BigInt で計算し、検証と暗号化で公開鍵の Montgomery の定数も BigInt で計算するようになりました。これまでは goesm の `bigmod` の 32 ビットの limb で計算していました (`NewPublicModulus` と `ExpPublicVarTime`。`crypto/rsa` と `crypto/internal/fips140/rsa` へのパッチから呼びます)。どちらも秘密ではないので、Go 自身の `ExpShortVarTime` と同じく、時間がこれらの値に依存してかまいません。結果とエラーは Go と同じです (`testdata/programs/rsaverify`)。`base64` の `Decode` は、8 バイトを BigInt である `uint64` にまとめなくなりました。2048 ビットの鍵による RS256 の JWT の検証は、Node.js で 2.0 ms から 0.15 ms、Bun で 3.0 ms から 0.28 ms になりました。
- `google.golang.org/protobuf` の `legacyLoadFileDesc` は、protoreflect のメソッドを持たないメッセージ型の記述子を `compress/gzip` で展開していました。この関数はスライスを直接展開するようになり (`internal/natives/patch/google.golang.org/protobuf/internal/impl`)、同じバイトを返し、不正な入力には同じエラーを返します (`testdata/usecases/libs/protolegacy`)。`io.Reader` を通して読んでいたため、`fetch` から HTTP のレスポンスを読むプログラムのようにどこかの `Read` がブロックするプログラムでは、この関数が async になり、それに伴ってすべてのメッセージの `String` メソッド、すべての `fmt.Sprintf`、エラーを書式化する protojson のデコーダーも async になっていました。Connect クライアントのバンドルの async 関数は 1,123 個から 198 個になりました。
- 唯一の `defer` 文が本体の先頭のレベルにあり、panic を recover できない関数を呼び、同期関数である関数は、`$rt.Defers` のフレームを作らず、defer した呼び出しをローカル変数に入れて `try` ブロックの後で実行します。1 回の呼び出しは Node.js で 130 ns から 3 ns、Bun で 50 ns から 12 ns になりました (`testdata/semantics/panics` の `SimpleDefers`)。defer した呼び出しが recover できるのは、`recover` を直接呼ぶときです。`recover` を含む関数リテラルか、`recover` を呼ぶ宣言された関数がこれにあたります (`Program.Recovers`)。
- 型が interface 型を実装するかどうか (interface 型への型アサーションと型 switch が調べます) を、型ごとにキャッシュします。protobuf はメッセージを `protoreflect.Message` にアサートし、アサートのたびにその 16 個のメソッドを探していました。
- JSON のコーデックを使う connect-go クライアントのローカルサーバーへの unary 呼び出しは、Node.js で 3.7 ms から 2.6 ms、Bun で 3.2 ms から 1.9 ms になりました。`fetch` をプロセス内で応答させたクライアント自身の処理は、1.66 ms から 0.86 ms と 3.66 ms から 1.34 ms になりました。
- go-toml による TOML 文書のデコードとエンコードは Bun で 16 ms から 10 ms (`compare/invoice`)、goldmark による GFM のレンダリングは 3.7 ms から 2.4 ms (`compare/gfm`) になりました。
- blocking 解析は、より多くの動的呼び出しについて、届き得る先を絞り込みます (`testdata/programs/asyncprecise`)。block する値をほかの経路で格納した場合の呼び出しは、これまでどおり待ちます (`testdata/programs/asyncflows`)。
  - interface 型の変数、unexported な struct の field、parameter、結果は、次の条件を満たすとき、その型の method だけを呼ぶとみなします (`internal/lower/ifacevars.go`)。条件は、既知の型の値しか持たないこと、アドレスを取られないこと、値をすべて代入・composite literal・引数・return から受け取ることです。これまでは `Read` が待つ `io.Reader` が 1 つあると、`io.Reader` を通したすべての `Read` が block していました。`crypto/rand.Reader` を通して `crypto/rand.Read` も async になっていました。同じ generic なコードから届くデコーダーの reader を通して、`json.Encoder.Encode` も async になっていました。パッチした `regexp` のエンジンのうち `inputString` と `inputBytes` しか読まないものは、それ自体が同期になり、`$sync` の複製を作りません。
  - 関数型の変数は、関数を返す結果が既知である宣言された関数の呼び出しからも値を受け取れます。`var copyenv = sync.OnceFunc(f)` がその例です。これまではプログラムのどこかで `func()` が block すると、`syscall` の `copyenv` を通して `os.Getenv` が async になっていました。さらに、`New` からそれを呼ぶ `sync.Pool` を通して、`fmt`、`regexp`、`encoding/json` も async になっていました。
  - 一部の関数値は、値が既知である関数型の変数にしか格納されません。その変数も、呼び出し、同種の変数への格納、nil との比較にしか使われません。このような関数値は、同じ signature を持つ未知の関数値の呼び出しでは数えません。package 変数にある block する `func(string) string` があっても、`[]func(string) string` を通した呼び出しは async になりません。
  - 一度も実行されない関数の中の関数リテラルにある呼び出しは、引数に渡す関数を数えなくなりました。これまでは `sync.OnceFunc` を使わないプログラムでも、その結果が呼ぶ `sync.Once.Do` が async になることがありました。
  - JavaScript から Go に渡る値は、これまでどおり未知として扱います。対象は、JavaScript が呼ぶ関数と method (entry の関数と、JavaScript が受け取る handle の method) の引数と、Go が JavaScript に渡す関数値です。後者には、これらの関数と method の結果と、`//goesm:import` の関数の引数があり、JavaScript はそれを Go に渡し返すことがあります (`test/js/poc.test.mjs`)。

### 修正

- `(?:[^"\\]+|\\.)*"` や `(?:a+b?)+c` のように繰り返しの中に繰り返しがあるパターンが、一致しない文字列の長さに対して指数時間かかる RegExp で照合されることはなくなりました。Go のエンジンは線形時間で照合します。前者は不要な内側の繰り返しを除いて変換し、後者は Go のエンジンで照合します。
- `MarshalJSON` メソッドが不正な JSON を返したときのエラーが、Go と同じ文と offset になりました。Go が "after array value" と書くところで "after array element" と書き、`*json.SyntaxError` の `Offset` は、エンコーダーの出力の中の位置ではなく、メソッドの出力の中の位置でした (`testdata/programs/jsonformat`)。
- protobuf の opaque API (Go での edition 2024 の標準) のメッセージのうち、メッセージの repeated field を持つものを、エンコード、デコード、マージ、比較できるようになりました。protobuf のランタイムは、この field の `*[]*T` が指すスライスを `[]pointer` として読みます。goesm はスライス自体を持つ field でしかこの読み方ができず、"unsafe pointer arithmetic on a pointer that does not point into a struct or array" という panic を起こしていました (`testdata/usecases/libs/protoopaque`。遅延してデコードする field も確かめています)。
- `[]*T` の field を別の型として読むポインタ (protobuf の `(*[]pointer)(p)` など) は、`unsafe.Pointer` に戻したとき、その field のアドレスになります。以前は field のアドレスと比べると等しくならず、アドレスの計算は panic し、`*[]*T` に変換し直しても別の型のまま読んでいました (`testdata/programs/unsafeoffsets`)。
- JavaScript が `any` 型の引数に渡すハンドルを、中の値の method を使って出力するようになりました。プログラム自身がハンドルの型の値を interface 型に変換していないと、fmt は `String` method を持つ型のフィールドを `&{0}` のように元の値のまま出力していました (`testdata/semantics/jspassback`)。
- ビルドの実行中に編集されたファイルについて、モジュールキャッシュが誤った module を残さないようになりました。goesm はファイルを parse したあと、キャッシュのキーを作るためにもう一度ファイルを読んでいたので、古い内容の module が新しい内容のキーで保存されていました。エディターが続けて 2 回保存すると、開発サーバーは、再起動しても、次にファイルが変わるまで 1 回目の保存の内容を表示し続けました。キーは parse した内容から作るようになり、そのあとで lowering が読むファイル (埋め込むファイルと source map の元のファイル) がキーのときと同じ場合にだけ、module を保存します。
- 別の関数型への変換を通して呼ぶ関数リテラル (`handler(func(n int) string { ... })(1)`) と、直接 range する関数リテラル (`for x := range func(yield func(int) bool) { ... }`) をビルドできるようになりました。goesm が生成するアロー関数を括弧で囲んでいなかったため、esbuild がその module を拒否していました。
- `type anything interface{}` のような名前付きの空インターフェース型への `json.Unmarshal` は、Go と同じく `map[string]interface{}` と `[]interface{}` の値を入れます。これまでランタイムの復号器は、名前付きの型のマップとスライスを作っていました。
- ポインタのスライス、配列、map の要素で `&T` を省いた composite literal (`[]*T{{f: g}}`) が関数型の field に格納する値も、その field の値として数えます。goesm はこの格納を見落としていました。そのため `g` が block しても field を通した呼び出しは同期のままで、`g` が返した Promise をそのまま使っていました (`testdata/programs/asyncprecise`)。
- テンプレートやリフレクションが呼ぶ method の結果としてだけ現れる型も、`String` と `Error` の method を保つようになりました。これまで `{{.At.Month}}` は `January` ではなく `1` を出力していました (`testdata/programs/templatemethods`)。
- 各 package が別の module になる場合 (`goesm build -split`、`goesm emit-ts`、その module を読み込む開発サーバー) も、package を 1 つずつ初期化するようになりました。初期化がブロックする package は module の top level で await し、JavaScript はその間にそれを import しない module の評価を進めていました。そのため、最初の package が待っている間に別の package の初期化が実行され、作りかけの状態を読むことがありました。最初の package が保持する mutex を見つけることもありました。Go では package の初期化中にほかの処理は動かないため、goesm はその mutex を待たないものに lower しています ("goesm did not lower this Lock to one that waits")。各 module は、評価の順でそれより前にある、初期化がブロックし得る最後の package も import するようになりました (`testdata/programs/splitinit`)。
- `sync.Once.Do` が、最初の呼び出しの関数が別の goroutine でブロックしているのを見つけた場合、自分の関数がブロックし得るときは、Go と同じくその関数が戻るのを待つようになりました。これまでは panic していました。このような呼び出しはもともと async なので、goesm はこれを待つ版に lower します。そのため、ブロックしない関数を渡す `Do` は同期関数のままです。ただし、この `Do` が別の goroutine でブロックしている関数を見つけた場合は、これまでどおり panic します。`OnceFunc`、`OnceValue`、`OnceValues` も同じく待ちます。関数が panic した場合、待っている `Do` の呼び出しは戻ります (`testdata/programs/oncewait`)。
- ブロックすることがある `json.Marshal` の呼び出し (待つ `MarshalJSON` を持つ値に対するもの) の `[]byte` は、関数が `string(b)` と `len(b)` にしか使わないときも、返されたスライスとして保持するようになりました。goesm はこのような局所変数に高速なエンコーダーの文字列を割り当てていましたが、このエンコーダーはブロックしない呼び出しだけを lower します。そのため `string(b)` が文字列ではなくスライスのオブジェクトになり、`len` は undefined になっていました (`testdata/programs/jsonmarshalwait`)。
- エントリーパッケージのエクスポートされた関数が関数の仮引数を呼ぶとき、その型の関数値のどれかがブロックするなら、その関数は async になります。JavaScript は Go から受け取った関数をその仮引数に渡すことがあるためです。export が受け取るか返す構造体型の関数フィールドも同じです。Go のコードがそのような関数を渡さない仮引数 (`func Apply(f func() string) string`) は Go が渡すものだけを持つと扱われ、`Apply` はブロックする `f` の Promise で計算していました (`test/js/poc.test.mjs`)。
- goesm の数値が wrap しないために負になった `uint` を、fmt は Go が `uint(0)-1` を 18446744073709551615 と表示するのと同じく `uint64` への変換として書式化するようになりました。以前は負の数として表示していました (`testdata/programs/sprintfconcat`)。
- ポスト量子暗号が native Go と一致するようになりました (`testdata/programs/pqcrypto`: ML-KEM、ML-DSA、SHA-3 と SHAKE、X25519、HKDF、ML-KEM-768 + X25519 を含む `crypto/hpke` のすべての KEM、KDF、AEAD)。
  - core type が配列である型パラメータの値 (`crypto/internal/fips140/mlkem` の `func polyAdd[T ~[n]fieldElement](a, b T)`) への添字アクセスが lowering に失敗し ("interface conversion: types.Type is *types.Interface, not *types.Array")、その関数は呼ぶと panic する stub になっていました。
  - 本体のない関数に引数 1 つの `//go:linkname` がある場合も、引数 2 つの場合と同じく、別のパッケージがそのシンボルに push した関数を呼ぶようになりました。`hmac.New` と `hkdf.Key` が呼ぶ `crypto/internal/fips140hash.Unwrap` は、`crypto/sha3` の hash で panic していました。
  - `chacha20poly1305` (`crypto/hpke` の ChaCha20-Poly1305、`crypto/tls`) が "invalid buffer overlap of output and input" で panic していました。vendor 版の `alias.AnyOverlap` が `reflect.Value.Pointer` のアドレスを比較するため、あらゆる slice の組が重なっていると判定されていました。`crypto/internal/fips140/alias` と同じく、backing array と offset を比較します。
- 使われないパッケージ変数の初期化子が、ポインタを含まない変数をそのアドレスを通じて変えるとき (`add` が `*p` に書き込む `var _ = add(&total)`)、または配列をその slice を通じて変えるとき、初期化子を省かなくなりました。
- 初期化式が待つ関数リテラルを渡す package 変数は、同じファイルのすぐ前の宣言がどこからも呼ばれない関数であっても、初期化を終えてからプログラムが先へ進むようになりました。これまでの goesm はそのリテラルを、実行されない前の関数の一部とみなし、await していませんでした (`testdata/programs/asyncflows/atinit`)。
- `encoding/json` が Go 1.27.2 から 1.27.5 までの修正に従うようになりました。float の範囲に収まらない数値 `1e999` は、±Inf を格納するのではなく、field を元の値のまま残し、`any` では 0 になります。文字列型の map のキーは、型に `MarshalText` method があっても文字列そのものになります。`UnsupportedValueError` は、NaN や無限大の値を `Value` に持ちます (`testdata/programs/jsonlegacy`)。

### JS calling ABI

- ブロックすることがあり、`js.Value` を 1 つだけ返すエクスポートされた関数の Promise が、その値で解決するようになりました。これまで wrapper は、呼び出しの結果ではなく呼び出しの Promise から値を読んでいたため、JavaScript は必ず `undefined` を受け取っていました。たとえば Worker の `func Fetch(request, env js.Value) js.Value` は `Response` を返しませんでした。
- `time.Time` は、同じ時刻の `Date` として両方向に渡るようになりました。スライス、マップ、構造体、ポインタ、`any` の中でも同じです。export した関数はこれを `Date` で返し、`Date` で受け取ります。`//goesm:import` の関数も `Date` を受け取り、`Date` を返します。これまではフィールドがエクスポートされていないため空のオブジェクトになり、引数はゼロ値の時刻になっていました。`Date` はミリ秒までで、ロケーションを持ちません。そのため JavaScript から戻る `time.Time` は、`encoding/json` が `Date` の JSON をデコードするときと同じく、ミリ秒までの UTC の時刻になります。`null` はゼロ値の時刻になり、有効な `Date` 以外の値は panic します。`*time.Time` はハンドルではなく `Date` か `null` になります。埋め込んだ `time.Time` と `*time.Time` は、フィールドを外側のオブジェクトに出すのではなく、`Time` という名前のフィールドになります。JavaScript が `any` に渡す `Date` は、`encoding/json` がデコードするときと同じく、その JSON の文字列になります。TypeScript と `emit-ts -dts` の宣言ファイルでは `Date` と `Date | null` になります ([docs/js-exports.ja.md](docs/js-exports.ja.md#変換))。

### ツール

- `goesm emit-ts -blocking` は、ビルドした各パッケージのモジュールの隣に `<package>.blocking.json` を書き出します。そのパッケージでブロックする関数と関数リテラルを、待つ操作までの最短の呼び出しの連なりとともに並べます。連なりはインターフェースのメソッド、関数値、関数の引数の呼び出しもたどり、そうした呼び出しが届きうるもののうちブロックするメソッドか関数を挙げます。待つ `Lock` からは、ミューテックスを保持している間にブロックするものへ進みます ([docs/js-exports.ja.md](docs/js-exports.ja.md#ブロックする関数))。
- `goesm emit-ts` が出力する TS→Go の source map (inline のものと `<module>.ts.map`) は、`.go` ファイルを絶対パスではなく module のディレクトリからの相対パスで示すようになりました。木を移動しても公開しても map が使えます。

## v0.0.1-beta.9

2026-10-30 にタグを付けました。v0.0.1-beta.8 からの差分は [v0.0.1-beta.8...v0.0.1-beta.9](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.8...v0.0.1-beta.9) で確認できます。

### バンドルサイズ

- connect-go で Connect のサービスを 1 つ提供する Cloudflare Worker のバンドルは、minify 後 4.5 MB (gzip で 1.18 MB) から 1.9 MB (gzip で 457 KB) になりました。Node での import は 570 ms から 210 ms に、unary 呼び出しの応答は 340 µs から 215 µs になりました (`testdata/usecases/worker`、`TestUseCaseWorker`)。
  - 変数の計算以外に効果を持たないパッケージ変数の初期化式と `init` 関数は、到達可能なコードがその変数を使わなければ出力しません。net/http の TLS の既定値、crypto/tls の表、nistec の P-256 の表、x/text の正規化の表が、TLS、X.509、楕円曲線を残していました。
  - FIPS 140 mode でだけ実行する `crypto/internal/fips140` の自己テストが、それを渡す `init` 関数を通じてハッシュ、AES、鍵導出を残すことはなくなりました。
  - 到達可能なコードの起点は entry パッケージだけになりました。モジュールのほかのパッケージは entry が使う部分だけを数えるので、サーバーは生成された connect-go のパッケージのクライアントと net/http のクライアントを含みません。
  - 引数が定数の reflection の `MethodByName` は、interface の値に格納される型のその名前のメソッドだけを残すようになりました。Go のリンカーと同じ扱いです。protobuf の descriptor の整形が `Get` を呼ぶため、`http.Client.Get` が残っていました。
- 同じ Worker のバンドルは、minify 後 1.70 MB (gzip で 413 KB) になりました。
  - `fetchHandler` だけでリクエストを処理するプログラムは、`*http.Server` を interface の値に格納しなくなりました。その型記述子が、reflection のために crypto/tls、crypto/x509、math/big を残していました。
  - 到達可能なコードが interface の値に格納しない型のメソッド表は空になりました。型アサーション、interface 経由の呼び出し、reflection のいずれもその表を参照しません。メソッドのシグネチャが、そこに現れる型を残していました。
  - 埋め込みによるメソッドを持つ名前のない struct 型のメソッド表は、副作用のない初期化式の中で設定するようになりました。その型を使うコードがなければ、バンドラーは型とメソッドをまとめて削除します。encoding/json/v2 の `Marshaler` などのラッパーが常に残っていました。
  - `var x, _ = f()` の形の初期化式も、`x` の計算以外に効果を持たず、到達可能なコードが `x` を使わなければ、値が 1 つの初期化式と同じく出力しません。edwards25519 の基点が残っていました。
- 同じ Worker のバンドルは、minify 後 1.52 MB (gzip で 369 KB) になりました。runtime が自身で処理しない値の `encoding/json` の `Marshal` と `Unmarshal` は、encoding/json 自身の実装 (`GOEXPERIMENT=nojsonv2`) の encoder と decoder で処理するようになりました。Go 1.27 の既定である json v2 を v1 の option で使った場合と同じ結果を返すよう変えてあり、エラー、途中までの結果、map の key、struct tag の名前、出力が一致します。json v2、jsontext とその表は出力しません (Worker の JSON のコードは約 190 KB から 47 KB になりました)。ただし、json v2 だけが呼ぶ `MarshalJSONTo` か `UnmarshalJSONFrom` という名前のメソッドを宣言するプログラムは json v2 を使います。`testdata/programs/jsonlegacy` が 5,000 件のランダムな例で native Go と比べます。

### 修正

- 名前のない struct 型の `reflect.Type` の `String` は、Go と同じく field の tag を表示するようになりました (`struct { F int "json:\"f\"" }`)。空の struct では `struct {}` です。

### ブロッキング解析

- entry から到達可能なコードについて、block するかどうかを判定し直すようになりました。実行されないコードが他のコードを async にすることはありません。この Worker では、connect-go と net/http のクライアントが使う `io.Pipe` のために `io.Reader` の `Read` が block し、protobuf の `Format` メソッドを通じてすべての `fmt.Sprintf` と `fmt.Errorf` が async になっていました。

## v0.0.1-beta.8

2026-10-21 にタグを付けました。v0.0.1-beta.7 からの差分は [v0.0.1-beta.7...v0.0.1-beta.8](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.7...v0.0.1-beta.8) で確認できます。

### JS calling ABI

- `//goesm:import` の関数には `{ panic("goesm:import") }` のような本体を書けるようになりました。goesm はその本体を取り込んだ関数に置き換えます。空のアセンブリファイルがなくても、`go build` と `go vet` がパッケージを受け付けます。
- 別のパッケージの struct 型へのポインタを引数に取る関数を export し、その型のメソッドが同じ型へのポインタを返す場合、entry はその型に JS のメソッドを 2 回付けていたため、esbuild が「The symbol ... has already been declared」で拒否していました。1 回だけ付けるようになりました。
- `//goesm:import "<モジュール>" <エクスポート名> lazy` は、関数を最初に呼んだ時点で動的な `import()` によってモジュールを読み込みます。バンドラーはそのモジュールを別のチャンクに分けます。関数は `await` の import と同じくブロックします ([docs/js-imports.ja.md](docs/js-imports.ja.md#ディレクティブ))。
- Go から JavaScript に渡す nil のスライスとマップは、`null` ではなく空の配列、`Uint8Array`、オブジェクト、`Map` になりました。対象は、export した関数の戻り値と `//goesm:import` の関数の引数です。JavaScript のコードが返す値と同じ形であり、戻り値の型からも `| null` がなくなりました。JavaScript からは、これまでどおり `null` も渡せます。
- `js` の struct タグで、JavaScript でのフィールド名を `json` タグより優先して指定できるようになりました。`` ID int `json:"id" js:"ID"` `` は JavaScript では `ID` になり、`js:"-"` を付けたフィールドは JavaScript に渡りません。

### syscall/js

- `Get`、`Index`、`Length`、`Call` は、真偽値、数値、文字列に対して panic せず、JavaScript のプロパティアクセスと同じように動くようになりました (`js.ValueOf("abc").Length()` は 3)。`undefined` と `null` に対しては、これまでどおり `*js.ValueError` で panic します。
- Promise を待つパッケージ `github.com/goesm-dev/goesm/promise` を追加しました。`promise.Await(p)` は Promise の値を返し、拒否された場合は拒否の理由を `js.Error` として返します。そのため、`errors.As` で `AbortError` を取り出せます。goesm はこの関数を `await` に変換し、Go の WebAssembly 版では `then` のコールバックで待ちます ([docs/dom.ja.md](docs/dom.ja.md#promise))。
- パッケージ `github.com/goesm-dev/goesm/jscompat` を追加しました。Go と JavaScript で振る舞いが違う処理について、Go のコードに JavaScript と同じ振る舞いを提供します。JavaScript の構文 (先読み、後読み、後方参照) のパターンを扱う `RegExp`、`Normalize` (NFC、NFD、NFKC、NFKD)、`Math.round` と同じく丸める `Round`、エンジンの `Cos`、`Sin` などの `Math` の関数、`selectionStart` などの UTF-16 の位置を変換する `UTF16Offset`、`ByteOffset`、`UTF16Len` があります ([docs/go-and-js.ja.md](docs/go-and-js.ja.md))。

### ツール

- `goesm emit-ts -dts` は、ビルドしたパッケージのエクスポートの宣言ファイル `<パッケージ>.d.ts` も書き出します。このファイルはほかのファイルを import しません ([docs/js-exports.ja.md](docs/js-exports.ja.md#typescript))。
- goesm がまだ変換できない関数の警告は、プログラムの起点から到達できるコードが呼び得る関数だけを数え、`-v` なしでも名前を表示するようになりました。`-v` を付けると、それぞれの位置と理由も表示します。これまでは `fmt` で出力するプログラムに対して、呼ばれることのない `internal/abi` と `internal/bytealg` の 19 個の関数について警告していました。

### regexp

- 定数のパターンは、バックトラックによる検索に入力の長さの 2 乗に比例する時間がかかり得る場合も、線形時間の場合と同じく engine の `RegExp` で照合するようになりました。`\d+x` や `(\w+)@(\w+)` のようにどこからでも始まり同じ範囲を走査し直すパターンと、`^(\S+)\s+(.*)$` や `unicode-range:\s*([^;]+);` のように並びの分け方を 1 回ずつ試すパターンが該当します。こうしたパターンだけを使うプログラムには、Go の parser とエンジン (gzip 後約 55 KB) が残らなくなりました。`(a+)+b` や `\d+\d+$` のようにさらに時間がかかり得るパターンでは、これまでどおり残ります。richinosan/toolbox の Image アプリで、独自の JS `RegExp` の wrapper の代わりに 14 個のパターンを `regexp.MustCompile` でコンパイルすると、gzip 後の大きさは 120.0 KB から 81.9 KB になります (wrapper では 79.2 KB)。

### バンドルサイズ

- 日本語など ASCII 以外の文字を含む文字列定数は、1 バイトごとの `\x` エスケープではなく、その文字列の JS の文字列 literal になりました。Go のバイト列への変換は module を読み込むときに 1 回だけ行います。`syscall/js` の呼び出しに渡す文字列は変換せずにそのまま渡します。`goesm build` はこうした文字を `\u` エスケープではなく UTF-8 で書き出します。日本語のメッセージを 300 件持つパッケージは、minify 後 62.0 KB から 27.5 KB に、gzip 後 8.1 KB から 7.5 KB になりました。
- `js.Value` を返す `//goesm:import` 関数は、JS の値を Go の値に変換する converter を通さずに値を直接包むようになりました。そうした関数だけを import するプログラムに converter が残らなくなりました。
- `syscall` は host の `fs`、`process`、`path` を runtime から 1 回だけ受け取り、`js.Value.Get` は単なるプロパティの読み出しになりました。これまでは `Get` のたびにこの 3 つの名前を確認していました。
- `time` は、`time.LoadLocation` などでタイムゾーンのデータを読み込むプログラムにだけ、タイムゾーンの規則の文字列 (最後の遷移より後の TZ 文字列) の parser を残すようになりました。
- bitSize が 64 で書式が定数の `'e'`、`'E'`、`'f'`、`'g'`、`'G'` である `strconv.FormatFloat` と `AppendFloat` の呼び出し、および bitSize が 64 の `strconv.ParseFloat` の呼び出しは、engine の数値の書式化と解析で変換し、Go と同じ結果を返すようになりました (約 17,000 件で Go と比較しました)。こうした float だけを変換するプログラムに、`strconv` の float 変換とその表 (minify 後約 25 KB) が残らなくなりました。
- `fmt.Print`、`Println`、`Printf` と、`os.Stdout` か `os.Stderr` に書く `Fprint`、`Fprintln`、`Fprintf` は、プログラムがこれらの変数に代入せず、アドレスも取らず、閉じもしない場合、`*os.File`、`internal/poll`、`syscall` のファイルの表を通さずに、書式化した文字列を host の標準出力か標準エラーに直接書くようになりました。文字列、bool、事前宣言された型の数値の `Println` と `Print` は、`Sprintf` と同じく文字列の連結になります。`fmt.Println("n =", n)` を呼ぶパッケージは gzip 後 49.4 KB から 30.7 KB になりました。
- `strings.Replacer` は、古い文字列を並べた 1 つの JS の `RegExp` になりました。空の古い文字列を含め、照合の順序は Go と同じです。これを使うプログラムに Go の trie と byte の replacer が残らなくなりました。

これらにより、richinosan/toolbox の Image アプリは gzip 後 92.1 KB から 79.3 KB に、Calendar アプリは 31.5 KB から 30.4 KB になりました。

## v0.0.1-beta.7

2026-10-17 にタグを付けました。v0.0.1-beta.6 からの差分は [v0.0.1-beta.6...v0.0.1-beta.7](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.6...v0.0.1-beta.7) で確認できます。

### バンドルサイズ

- すべての case が bool、文字列、数値の型 (`int64` と `uint64` を除く) の定数である `switch` は、比較を並べて case の番号を選ぶ代わりに、tag に対する JS の `switch` になりました。
- ASCII 以外の rune の `unicode.ToUpper` と `ToLower` は engine の `toUpperCase` と `toLowerCase` になりました。engine の完全な対応が複数の rune になる場合は Go の単純な対応を返します。大文字小文字を変換するプログラムに `CaseRanges` (minify 後約 10 KB) が残らなくなりました。engine のものより新しい Unicode のバージョンで追加された大文字と小文字の組は変換しません。
- 呼び出す場所で要素の型が整数か文字列の型と決まっている `slices.Sort` (`sort.Ints` と `sort.Strings` 経由も含む) の呼び出しは、engine の sort を直接呼ぶようになりました。それだけをソートするプログラムに `slices.Sort` とその pdqsort (minify 後約 7 KB) が残らなくなりました。

## v0.0.1-beta.6

2026-10-17 にタグを付けました。v0.0.1-beta.5 からの差分は [v0.0.1-beta.5...v0.0.1-beta.6](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.5...v0.0.1-beta.6) で確認できます。

### ブロッキング解析

- 関数 literal、宣言された関数、nil しか代入されず、アドレスも取られない関数型の変数の呼び出しは、そのどれかがブロックするときだけブロックするようになりました。これまでは、プログラムのどこかで同じシグネチャの関数値が 1 つでもブロックするとブロックするとみなしていました。そのため、1 つのプログラムとしてビルドするアプリ (gosfc) では、こうした変数を呼ぶ Vue コンポーネントの setup が async になり、Vue がその setup を使えないことがありました。

## v0.0.1-beta.5

2026-10-17 にタグを付けました。v0.0.1-beta.4 からの差分は [v0.0.1-beta.4...v0.0.1-beta.5](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.4...v0.0.1-beta.5) で確認できます。

### JS 呼び出しの ABI

- `any` に入って JavaScript に渡るハンドル (ルックアップ関数が返すジェネリック型のインスタンスへのポインタなど) も、export された関数のシグネチャに現れる型のハンドルと同じように公開メソッドを持つようになりました。その `any` に入ったスライス、マップ、構造体の中のハンドルや、それらのメソッドが返すハンドルも同じです。また JavaScript は、Go のコードがその interface に変換していない型のハンドルも、その型が実装する interface を受け取る引数に渡せます。gosfc は、コンポーネントの `vue.Ref` のバインディングをこの方法で読みます。
- `goesm emit-ts` と `goesm build -split` は複数のパッケージを受け取り、1 つのプログラムとしてビルドするようになりました。どのパッケージも JS 呼び出しの ABI を持つエントリーになり、それらが共有するパッケージは 1 回だけ変換されるので、各モジュールは状態を共有します。ほかのエントリーがインポートするエントリーは、JavaScript 向けのラッパーではなく Go のコードとして呼ばれます。gosfc はアプリのすべてのコンポーネントをこの方法で 1 つのプログラムとしてビルドします。
- `//goesm:import` の関数が `*string` のような構造体以外へのポインタを返せるようになりました。`null` と `undefined` は nil に、それ以外の値はその値へのポインタになります。引数にも使えます。
- `js.FuncOf` で作った関数は、その Go の関数自身がブロックしない限り、結果をそのまま返すようになりました。これまでは `js.FuncOf` に渡した関数のどれか 1 つがブロックすると、すべてが Promise を返していました。

### 標準ライブラリ

- `time.Local` がホストのタイムゾーンの規則に従うようになりました。JavaScript の `Date` と同じく、夏時間の切り替えをまたいだ時刻には、起動時のオフセットではなくその時期のオフセットが使われます。ゾーン名は `UTC-5` のようにオフセットから付けます。`IsDST` は 182 日前か 182 日後のオフセットより大きいかどうかを返すので、Europe/Dublin のように時計を戻す夏時間のゾーンでは Go と異なります。

### バンドルサイズ

- インターフェース経由で呼ばれるメソッドは、プログラムがその型の値をインターフェースに入れる場合にだけ残すようになりました。`err.Error()` を読むプログラムのように、どこかで `String` や `Error` を呼ぶプログラムにも、`time.Time` の書式化が入らなくなります。また、package reflect を使わないプログラムでは、値をインターフェースに入れても、その中身 (タイマーの `chan time.Time` など) まで入れたことにはしません。
- `strconv.IsPrint` と `strconv.Quote` のエスケープは、Go の表 (7 KB) の代わりにエンジンの Unicode の表を使うようになりました。浮動小数点数の書式化も、`formatBase10` の代わりにエンジンの整数の書式化を使います。エンジンの Unicode より新しい文字は印字可能と見なしません。

## v0.0.1-beta.4

2026-10-06 にタグを付けました。v0.0.1-beta.3 からの差分は [v0.0.1-beta.3...v0.0.1-beta.4](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.3...v0.0.1-beta.4) で確認できます。

生成コードの速度とバンドルサイズを、手書きの JavaScript にさらに近づける変更です。Go のコードの書き方も、それを呼ぶ JavaScript の書き方も変わりません。

### 性能

- インターフェース経由でメソッドが呼ばれる型のインターフェース値は、その型のメソッドを持つ box クラスのインスタンスになりました。インターフェース呼び出しはその値に対するメソッド呼び出しになります。構造体へのポインタはそれ自身がインターフェース値になるので、変換してもアロケーションは発生しません。[#86](https://github.com/goesm-dev/goesm/pull/86) [#88](https://github.com/goesm-dev/goesm/pull/88)
- int64 や uint64 の 1 つのフィールドへの代入が続く箇所では、ローカル変数にコピーして計算し、最後に 1 回だけフィールドに書き戻します。これにより、V8 は値をマシンワードのまま扱います。Node.js での Rand64 は 33 ms から 14 ms になり、BigInt を使う手書きの JavaScript と同じ速さになりました。[#78](https://github.com/goesm-dev/goesm/pull/78)
- `iter.Pull` と `Pull2` は、単純なシーケンスのリテラルを goroutine の切り替えではなく JavaScript のジェネレーターで進めます。`iter.Pull` を使うプログラムでも、fmt、encoding/json、sort は同期のまま動きます。[#80](https://github.com/goesm-dev/goesm/pull/80) [#83](https://github.com/goesm-dev/goesm/pull/83)
- ループが添字でアクセスするスライスは、配列、オフセット、長さをループの前に 1 回だけ読み込みます。Node.js での NBody は、手書きの JavaScript の 1.20 倍から 1.03 倍になりました。[#87](https://github.com/goesm-dev/goesm/pull/87)
- 型が分かっているポインタへの `json.Unmarshal` は、box を作らずにデコードします。JSON の配列は最終的な長さで作ります。1 回の呼び出しあたりのアロケーション量は、手書きの JavaScript と比べて JSON カーネルで 2.33 倍から 1.84 倍に、Handle で 2.16 倍から 1.66 倍になりました。[#89](https://github.com/goesm-dev/goesm/pull/89)
- `slices.Sort` は、32 ビットに収まる整数を Int32Array で、文字列のスライスをその場でソートします。Sort カーネルは手書きの JavaScript と比べて、Node.js で 1.12 倍から 1.00 倍に、Bun で 1.23 倍から 1.07 倍になりました。[#90](https://github.com/goesm-dev/goesm/pull/90)
- [#84](https://github.com/goesm-dev/goesm/pull/84) 時点のベンチマークでは、goesm の幾何平均はネイティブ Go の 1.03〜1.10 倍です。合計時間は、すべてのランタイムで 4 つのコンパイラーのうち最短です。[#84](https://github.com/goesm-dev/goesm/pull/84)

### バンドルサイズ

- `json.Unmarshal` の呼び出しがすべて runtime だけで decode できる型 (method がなく、tag が単純で、配列も、すでに pointer を持ちうる interface もない型) への decode であるパッケージは、encoding/json を import しなくなりました。runtime が入力を検査し、Go と同じ merge の規則で decode し、encoding/json 自身のエラーを返します。struct の slice に JSON を decode するだけのプログラムは、minify 後 553 KB から 36 KB (gzip で 152 KB から 12.6 KB) に、Node.js での起動時間は 57 ms から 7 ms になりました。[#98](https://github.com/goesm-dev/goesm/pull/98)
- regexp のパターンがすべてコンパイル時に分かるプログラムでは、変換後のパターンが同じマッチを線形時間で見つけられる場合に、エンジンの RegExp でマッチします。このとき regexp のパーサーとエンジンはバンドルに入りません。`strconv.Atoi`、`strings.TrimSpace`、`strings.Split` は、unicode のテーブルや NumError のメソッドを引き込まなくなりました。日付を解析するカレンダーのパッケージでは、strings と strconv による増分が gzip で 10.2 KB から 1.9 KB に、regexp による増分が 55.6 KB から 4.5 KB に減りました。[#85](https://github.com/goesm-dev/goesm/pull/85)
- メソッドテーブルは、Go のリンカーと同じく、到達可能なコードがインターフェース経由で呼ぶメソッドだけを残します。unicode のカテゴリーとスクリプトのテーブルは、それを使いうる regexp パターンがなければ取り除かれます。Markdown のバンドルは gzip で 215 KiB から 163 KiB になりました。[#82](https://github.com/goesm-dev/goesm/pull/82)
- 副作用がないとみなすパッケージ変数の初期化式が増えました。空の init 関数は出力せず、strconv の 128 ビットの 10 のべき乗は必要なときに計算します。neverthrow との比較で使う標準ライブラリ版のバンドルは、gzip で 101 KiB から 52 KiB になりました。[#81](https://github.com/goesm-dev/goesm/pull/81)
- 定数の書式を持つ `fmt.Errorf` と `fmt.Sprintf` は、`%w`、`%q`、エラーの引数も文字列連結に変換します。構造体の記述子も小さくなりました。Vue との比較でのサイズは、Vue の 2.16 倍から 1.22 倍になりました。[#79](https://github.com/goesm-dev/goesm/pull/79)

### 修正

- 符号なし整数への `-0` の `json.Unmarshal` は、0 を格納せず Go と同じエラーを返すようになりました。[#98](https://github.com/goesm-dev/goesm/pull/98)
- 名前が ASCII 以外の大文字で始まる構造体フィールドは、export されるようになりました。ASCII 以外の文字で始まる非公開のフィールドは、export されなくなりました。[#81](https://github.com/goesm-dev/goesm/pull/81)

### 比較スイートと CI

- compare/ のリアクティビティは Vue 3.5 のアルゴリズムに合わせました。標準ライブラリを使う版に加えて、バンドルサイズを意識して書いた Go パッケージの版も比較します。[#79](https://github.com/goesm-dev/goesm/pull/79) [#81](https://github.com/goesm-dev/goesm/pull/81)
- マージ後に走る pull request の CI が、`main` への push の CI を取り消さなくなりました。[#77](https://github.com/goesm-dev/goesm/pull/77)

## v0.0.1-beta.3

2026-10-06 にタグを付けました。v0.0.1-beta.2 からの差分は [v0.0.1-beta.2...v0.0.1-beta.3](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.2...v0.0.1-beta.3) で確認できます。

JavaScript から Go の export を普通の JavaScript の値で呼べるようになりました。バンドルは大きく縮み、syscall/js の呼び出しは DOM を扱えるほど速くなりました。新しい比較スイートで goesm と人気の JavaScript ライブラリを比べ、そこで見つかった高速化もこのバージョンに含めています。

### 互換性のない変更

- **export された関数とメソッドは、普通の JavaScript の値を受け取り、返します。** [#68](https://github.com/goesm-dev/goesm/pull/68)
  - 文字列は JS の文字列に、スライスは配列になります。構造体は、encoding/json と同じ規則でフィールド名をプロパティ名にした普通のオブジェクトになります。キーが文字列のマップは普通のオブジェクトに、それ以外のマップは Map になります。
  - 最後の結果が `error` の場合、エラーは `GoError` として throw されます。その `GoError` を Go に渡すと、元の Go のエラーに戻ります。
  - `http.Handler` を返す関数からは fetch ハンドラーが得られます。書き方は `export default { fetch: Handler() }` です。
  - メソッドを持つ構造体型へのポインタ、空でないインターフェース、チャネルはハンドルとして渡ります。ハンドルのメソッドも同じ規則で値を変換します。
  - TypeScript からは JavaScript の型が見えます。
  - **移行方法:** 手書きの変換を削除してください。`rt.fromJSString`、`rt.toJSString`、`rt.sliceLit`、`rt.toArray`、`rt.icall(err, "Error")` の呼び出しは不要になり、エントリーモジュールはランタイムを `$runtime` として再 export しなくなりました。詳しくは [docs/js-exports.ja.md](docs/js-exports.ja.md) を参照してください。

### 新機能

- 引数が真偽値、数値、文字列、`js.Value`、`js.Func`、`nil` だけの `syscall/js` の呼び出しは、JavaScript のプロパティアクセスと関数呼び出しに直接コンパイルされます。Node.js で syscall/js 経由の `add(1, 2)` は 173 ns から 23 ns になりました。`honnef.co/go/js/dom/v2` のような `GOOS=js` 向けのライブラリは、そのまま動きます。Go から DOM を使う方法は [docs/dom.ja.md](docs/dom.ja.md) にあります。[#72](https://github.com/goesm-dev/goesm/pull/72)
- compare/ は、同じ処理を goesm でビルドした Go のパッケージと、人気のライブラリを使う JavaScript の両方で実行し、gzip サイズと Node.js と Bun での時間を比べます。対象は luxon、neverthrow、connect-es、React、VitePress の markdown-it、Astro の remark、Vue のリアクティビティ、Tailwind CSS です。[#71](https://github.com/goesm-dev/goesm/pull/71) [#76](https://github.com/goesm-dev/goesm/pull/76)

### バンドルサイズ

- メソッドテーブルは、Go のリンカーと同じく、動的に呼ばれうるメソッドだけを載せます。副作用のない初期化式を持つパッケージ変数は、使われなければ取り除かれます。time は syscall/js を使わずにホストの UTC オフセットを読みます。[#70](https://github.com/goesm-dev/goesm/pull/70)
- エントリーモジュールはランタイムを再 export しなくなりました。[#68](https://github.com/goesm-dev/goesm/pull/68)

| `goesm build -minify`、gzip -9 | v0.0.1-beta.2 | v0.0.1-beta.3 |
| --- | ---: | ---: |
| 標準ライブラリなし | 23,619 B | 3,561 B |
| `time` の関数 6 つ | 47,774 B | 13,510 B |
| `fmt.Sprintf` | 140,505 B | 94,778 B |
| `regexp`、`strconv`、`time` | 131,053 B | 93,887 B |

### 性能

- fmt の `Sprintf` と `Errorf` は、エラーと Stringer の `%v` と `%s`、`Errorf` の 1 つの `%w` を文字列連結で整形します。`range []byte(s)` は文字列をコピーせずに走査し、`utf8.Valid` は 64 ビットのワードを読まなくなりました。[#71](https://github.com/goesm-dev/goesm/pull/71)
- 64 バイト以上の ASCII 以外を含む文字列は、エンジンの UTF-8 エンコーダーとデコーダーで JavaScript との境界を越えます。省略できる境界チェックが増え、構造体のスライスを走査する range ループは、要素をコピーせず、使うフィールドだけを読みます。[#73](https://github.com/goesm-dev/goesm/pull/73)
- ゼロ値はモジュールの定数になりました。インターフェースに変換した構造体のポインタはそのインターフェース値を再利用し、フィールドと要素へのポインタは WeakMap ではなくオブジェクト自身に保持します。[#74](https://github.com/goesm-dev/goesm/pull/74)
- 一部の引数を通してだけブロックする関数には同期版が作られ、ブロックしない引数での呼び出しはそちらを使います。net/http を import するプログラムでも、`fmt.Sprintf` が非同期にならなくなりました。[#75](https://github.com/goesm-dev/goesm/pull/75)
- 比較スイートでは、[#71](https://github.com/goesm-dev/goesm/pull/71) で Vue のワークロードが 102 ms から 42 ms になりました。[#73](https://github.com/goesm-dev/goesm/pull/73) で VitePress の goldmark 版の時間は Node.js で 0.62 倍、Bun で 0.47 倍になり、[#74](https://github.com/goesm-dev/goesm/pull/74) で Vue のワークロードはさらに 2.2〜3.2 倍速くなりました。connect-es は [#74](https://github.com/goesm-dev/goesm/pull/74) と [#75](https://github.com/goesm-dev/goesm/pull/75) でそれぞれ 10〜20% 速くなりました。

### 修正

- protobuf の repeated のメッセージフィールドで要素が失われていました。10 件のメッセージを含むレスポンスで、その一部が nil になっていました。[#69](https://github.com/goesm-dev/goesm/pull/69)
- `fmt.Sprintf` の高速パスが fmt 本来の処理に切り替わるとき、引数の `Error` と `String` のメソッドを 2 回呼んでいました。[#73](https://github.com/goesm-dev/goesm/pull/73)

## v0.0.1-beta.2

2026-10-05 にタグを付けました。v0.0.1-beta.1 からの差分は [v0.0.1-beta.1...v0.0.1-beta.2](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.1...v0.0.1-beta.2) で確認できます。

新しい `//goesm:import` ディレクティブで、Go のコードから JavaScript と TypeScript を呼べるようになりました。

### 新機能

- 本体のない関数宣言と、値のないパッケージ変数で、ES モジュールの export を import できます。[#58](https://github.com/goesm-dev/goesm/pull/58)

  ```go
  //goesm:import "./format.ts" formatPrice
  func formatPrice(yen int, currency string) string
  ```

  - 引数と結果は Go の型に従って変換されます。対象は文字列、数値、スライス、マップ、encoding/json と同じ規則でフィールド名を付けた構造体、関数、`js.Value`、`any` です。
  - 最後の結果が `error` の場合、throw された例外や reject を受け取ります。`await` を付けると、Promise を返す関数がブロックする Go の関数になります。
  - 呼び出しのコストは、JavaScript から同じ関数を呼ぶ場合より数ナノ秒多い程度で、syscall/js 経由の 3〜160 分の 1 です。
  - 詳しくは [docs/js-imports.ja.md](docs/js-imports.ja.md) を参照してください。
- `await` を付けずに import した関数が Promise を返すと、ディレクティブを示すメッセージで panic します。以前は Promise が誤った値に変換されていました。throw された文字列、null、数値は `Error` になります。[#67](https://github.com/goesm-dev/goesm/pull/67)
- `goesm build` は `node:`、`bun:`、`cloudflare:` の import をバンドルせずに残します。`//goesm:import` で指定したモジュールが見つからない場合は、goesm の内部エラーではなく利用者のエラーとして報告します。[#67](https://github.com/goesm-dev/goesm/pull/67)

### 性能

- 構造体のフィールドなど BigInt で表される int64 と uint64 のビット演算は、V8 でマシンワードのまま計算されるようになりました。Node.js での Rand64 は 137 ms から 51 ms になりました。[#64](https://github.com/goesm-dev/goesm/pull/64)
- `iter.Pull` のコルーチンは、チャネル操作ではなく Promise の resolve で切り替わります。Node.js で 1 つの値あたり約 1.7 µs から 0.75 µs になりました。[#65](https://github.com/goesm-dev/goesm/pull/65)
- ASCII 以外を含む文字列の UTF-8 と UTF-16 の変換は、Node.js で速くなり、Bun では数倍速くなりました。[#58](https://github.com/goesm-dev/goesm/pull/58)
- 生成されたエンコーダーによる `json.Marshal` は、テキストの確認に正規表現の走査ではなく、エンコードした UTF-8 を使います。[#66](https://github.com/goesm-dev/goesm/pull/66)

## v0.0.1-beta.1

2026-10-05 にタグを付けました。v0.0.1-beta.0 からの差分は [v0.0.1-beta.0...v0.0.1-beta.1](https://github.com/goesm-dev/goesm/compare/v0.0.1-beta.0...v0.0.1-beta.1) で確認できます。

このバージョンでは、Go の値の表現とコードの変換方法を見直し、出力が手書きの JavaScript と同じ速さで動くようにしました。[#53](https://github.com/goesm-dev/goesm/pull/53) 時点のベンチマークでは、goesm の幾何平均はネイティブ Go の 1.00〜1.07 倍で、手書きの JavaScript は 0.91〜1.08 倍です。サポート範囲をユースケースごとに定め、HTTP サーバーと差分ビルドにも対応しました。

### 新機能

- [docs/use-cases.ja.md](docs/use-cases.ja.md) に、Node.js、エッジ、ブラウザ、JavaScript や TypeScript から import するライブラリのそれぞれで動く典型的なコードをまとめました。各項目はテストか手作業で確認しています。[#49](https://github.com/goesm-dev/goesm/pull/49)
  - `http.ListenAndServe` は `node:http`、`Bun.serve`、`Deno.serve` で動きます。`rt.fetchHandler` は `http.Handler` を Cloudflare Workers 向けの fetch ハンドラーに変換します。
  - net/http のクライアントは、ブラウザ以外でリダイレクトをたどります。
  - 生成ファイルの先頭に `// @ts-nocheck` を付けるので、Next.js や Vite のような strict な設定のプロジェクトでもそのまま使えます。呼び出し側からは、引き続き Go の API の型が見えます。
- 差分ビルドに対応しました。goesm は変換したパッケージごとの TypeScript モジュールを、ユーザーキャッシュディレクトリの `goesm/modules` か `$GOESMCACHE` に保存し、変更のあったパッケージだけを変換し直します。`GOESMCACHE=off` でキャッシュを無効にできます。[#54](https://github.com/goesm-dev/goesm/pull/54)
- [docs/concurrency.ja.md](docs/concurrency.ja.md) で並行処理のモデルを説明しました。goroutine はプリエンプションなしで 1 つのスレッド上で動きます。`runtime.Gosched` はホストのタイマーと I/O にも処理を譲るようになり、これを使ってポーリングするループが動きます。[#57](https://github.com/goesm-dev/goesm/pull/57) [#59](https://github.com/goesm-dev/goesm/pull/59)
- `js.FuncOf` のコールバックが返した Promise は、そのまま JavaScript に渡ります。[#51](https://github.com/goesm-dev/goesm/pull/51)

### 表現の見直しと性能

- インターフェースのメソッドを型ごとのプロトタイプに置き、V8 がインターフェース呼び出しをインライン化できるようにしました。[#34](https://github.com/goesm-dev/goesm/pull/34)
- ローカル変数の `[]bool` はバイト列で表します。[#35](https://github.com/goesm-dev/goesm/pull/35) [#44](https://github.com/goesm-dev/goesm/pull/44)
- `slices.Sort` と、それを使う `sort.Ints` と `sort.Strings` は、整数と文字列をエンジンのソートで並べます。[#36](https://github.com/goesm-dev/goesm/pull/36)
- ループの添字が範囲内だと分かる箇所では、境界チェックを省きます。[#37](https://github.com/goesm-dev/goesm/pull/37) [#44](https://github.com/goesm-dev/goesm/pull/44)
- `strings.Builder` は文字列の連結で文字列を組み立て、`strings.Split` と `Join` はエンジンの実装を使います。[#38](https://github.com/goesm-dev/goesm/pull/38)
- キーが真偽値、整数、文字列、チャネルのマップは、キーをそのまま JavaScript の Map に使います。[#39](https://github.com/goesm-dev/goesm/pull/39)
- よく使う書式指定子の `fmt.Sprintf` は文字列連結で整形し、書式が定数の呼び出しはコンパイル時に文字列連結に変換します。[#40](https://github.com/goesm-dev/goesm/pull/40) [#42](https://github.com/goesm-dev/goesm/pull/42) [#50](https://github.com/goesm-dev/goesm/pull/50)
- encoding/json は単純な値を 1 回の走査でエンコードとデコードします。静的に型が分かる `json.Marshal` の呼び出しには、エンコーダーを生成します。[#41](https://github.com/goesm-dev/goesm/pull/41) [#42](https://github.com/goesm-dev/goesm/pull/42) [#52](https://github.com/goesm-dev/goesm/pull/52) [#60](https://github.com/goesm-dev/goesm/pull/60)
- 頻繁に使う int64 と uint64 のローカル変数は、BigInt ではなく 2 つの int32 で保持します。`GOESM_SPLIT64=off` でこの変換を無効にできます。[#50](https://github.com/goesm-dev/goesm/pull/50)
- JavaScript との境界を越える ASCII の文字列は、再度の走査を省きます。ASCII 以外を含む文字列の変換も速くなりました。[#45](https://github.com/goesm-dev/goesm/pull/45) [#56](https://github.com/goesm-dev/goesm/pull/56)
- すぐに完了するチャネル操作は await しなくなり、math/big のワード演算も速くなりました。[#62](https://github.com/goesm-dev/goesm/pull/62)
- ブロックしないコードは、`iter.Pull` やブロックしうる呼び出しの近くにあっても同期のまま残ります。[#61](https://github.com/goesm-dev/goesm/pull/61)
- bench/ に、Go では速く JavaScript への変換では遅くなりうる処理を測るカーネルと、各実装が最も遅くなるカーネルの表を追加しました。[#63](https://github.com/goesm-dev/goesm/pull/63)

### バンドルサイズ

- 副作用のない初期化式を持つパッケージ変数と、どこからも使われない型は、バンドラーが取り除けるようになりました。`strings.ToUpper` だけを使うライブラリは gzip で 93 KB から 27 KB に、fmt の hello world は 222 KB から 132 KB になりました。[#43](https://github.com/goesm-dev/goesm/pull/43)

### 修正

- `^ab*` のように `^` で固定したパターンに量指定子が続く regexp が、何にもマッチしませんでした。goldmark の GFM タスクリストも動くようになりました。[#33](https://github.com/goesm-dev/goesm/pull/33)
- キーをハッシュするマップのエントリーを上書きすると、gc と同じく新しいキーが残ります。[#39](https://github.com/goesm-dev/goesm/pull/39)
- TypeScript のプリミティブ型や JavaScript のグローバルと同じ名前の識別子と、添字で取り出した関数値の呼び出しを、正しくコンパイルします。[#49](https://github.com/goesm-dev/goesm/pull/49)
- ASCII 以外の長いテキストの変換で RangeError が起きることがありました。[#56](https://github.com/goesm-dev/goesm/pull/56)

## v0.0.1-beta.0

2026-10-05 にタグを付けました。最初にタグを付けたバージョンで、[#32](https://github.com/goesm-dev/goesm/pull/32) までのすべての変更を含みます。コミットの一覧は [v0.0.1-beta.0 までのコミット](https://github.com/goesm-dev/goesm/commits/v0.0.1-beta.0) で確認できます。

goesm は Go のパッケージをネイティブな ES モジュールにコンパイルします。出力は Go のパッケージごとに 1 つの TypeScript モジュールで、バンドラー、Node.js、Bun、ブラウザからそのまま import できます。WebAssembly は使いません。この最初のベータ版は、Go 言語の大部分と、標準ライブラリのかなりの部分を Go 自身のソースからコンパイルします。結果はネイティブ Go と突き合わせて検証しています。

### コマンド

- `goesm emit-ts` はホストのバンドラー向けに TypeScript のツリーを書き出し、`goesm build` は埋め込みの esbuild でそれを 1 つの ES モジュールにバンドルします。`-split` を付けると Go のパッケージごとにモジュールを書き出します。ソースマップは `.go` ファイルを指します。[#1](https://github.com/goesm-dev/goesm/pull/1)
- `-overlay` は go コマンドの overlay 形式を受け付けます。`//line` ディレクティブがあれば、型エラーとソースマップは元のファイルを指します。gosfc は Vue コンポーネントの Go ブロックにこの仕組みを使います。[#3](https://github.com/goesm-dev/goesm/pull/3)
- `-toolexec` で otelc などのツールを実行できます。この指定は `GOFLAGS` からも読み取ります。[#12](https://github.com/goesm-dev/goesm/pull/12)
- `goesm version` は、モジュールのバージョンと、goesm のビルドに使った Go のバージョンを表示します。goesm は `go get -tool` か `go install` でインストールします。バイナリと npm パッケージは配布しません。[#4](https://github.com/goesm-dev/goesm/pull/4)

### 言語とランタイム

- `main` パッケージは、Node.js と Bun の上でネイティブ Go と同じように動きます。標準出力、標準エラー出力、終了ステータス、終了ステータス 2 を伴う Go の `panic:` の報告、デッドロックのエラーが Go と一致します。`print` と `println` は、Go のランタイムと同じ形式で標準エラー出力に書きます。[#2](https://github.com/goesm-dev/goesm/pull/2) [#6](https://github.com/goesm-dev/goesm/pull/6)
- int64 と uint64 は BigInt で表し、Go と同じく桁あふれで折り返します。int、uint、uintptr は数値のままです。export された関数は、int64 と uint64 を `bigint` として受け取り、返します。[#7](https://github.com/goesm-dev/goesm/pull/7)
- complex64 と complex128、`new(expr)`、後方への `goto`、range-over-func の本体でのブロックする操作と `defer` と `goto`、ジェネリック関数内のローカル型、`iter.Pull` と `Pull2` が動きます。[#5](https://github.com/goesm-dev/goesm/pull/5) [#10](https://github.com/goesm-dev/goesm/pull/10) [#16](https://github.com/goesm-dev/goesm/pull/16)
- `recover` は、Go と同じく、defer された関数が直接呼んだときだけ panic を回復します。[#10](https://github.com/goesm-dev/goesm/pull/10)
- goroutine は 1 つのスレッド上の async 関数として動きます。`sync.Mutex.Lock` は同期的に動くので、ロックするだけのコードは非同期になりません。[#6](https://github.com/goesm-dev/goesm/pull/6)
- `//go:embed`、標準ライブラリ以外での `//go:linkname`、goroutine ローカルストレージ、フィールドのオフセットに対する `unsafe` のポインタ演算が動きます。[#12](https://github.com/goesm-dev/goesm/pull/12) [#13](https://github.com/goesm-dev/goesm/pull/13)
- goesm がまだ変換できない関数は、ビルドを失敗させずに、呼ぶと panic するスタブになります。スタブの一覧は `goesm build -v` で表示できます。[#12](https://github.com/goesm-dev/goesm/pull/12)

### 標準ライブラリ

- reflect を置き換えたので、fmt、encoding/json、reflect が Go のソースからコンパイルでき、ネイティブ Go と同じ結果を返します。[#8](https://github.com/goesm-dev/goesm/pull/8)
- time のタイマーはホストのタイマーの上で動きます。[#9](https://github.com/goesm-dev/goesm/pull/9)
- math/big が正確に動くので、RSA、ECDSA、ECDH、Ed25519、x509 はネイティブ Go と同じ結果を返します。[#16](https://github.com/goesm-dev/goesm/pull/16)
- Pure Go の crypto、crypto/rand、hash/maphash、unique、log/slog が動きます。os は Node.js と Bun の上で `node:fs` を使い、os/signal は `process.on` を使い、net/http のクライアントは fetch を使います。[#6](https://github.com/goesm-dev/goesm/pull/6) [#10](https://github.com/goesm-dev/goesm/pull/10) [#12](https://github.com/goesm-dev/goesm/pull/12)
- otelc で計装したプログラムが動き、Node.js、Bun、ブラウザから OTLP/HTTP でエクスポートできます。詳しくは [docs/otelc.ja.md](docs/otelc.ja.md) を参照してください。[#12](https://github.com/goesm-dev/goesm/pull/12) [#13](https://github.com/goesm-dev/goesm/pull/13)

### 性能

- 構造体のフィールドをクラスに宣言し、スライスの添字アクセスをインライン化し、`[]byte` を Uint8Array で表すようにしました。インターフェース呼び出しは呼び出し箇所ごとに動的な型のメソッドテーブルを引き、数値の整形はエンジンが行います。[#14](https://github.com/goesm-dev/goesm/pull/14) [#15](https://github.com/goesm-dev/goesm/pull/15) [#17](https://github.com/goesm-dev/goesm/pull/17) [#20](https://github.com/goesm-dev/goesm/pull/20) [#21](https://github.com/goesm-dev/goesm/pull/21) [#23](https://github.com/goesm-dev/goesm/pull/23) [#25](https://github.com/goesm-dev/goesm/pull/25) [#26](https://github.com/goesm-dev/goesm/pull/26) [#32](https://github.com/goesm-dev/goesm/pull/32)
- [#31](https://github.com/goesm-dev/goesm/pull/31) 時点のベンチマークでは、goesm の幾何平均はネイティブ Go の 2.6〜3.8 倍で、Go の WebAssembly 版は 2.7〜3.4 倍です。[#31](https://github.com/goesm-dev/goesm/pull/31)

### 適合性

- Go 自身の `$GOROOT/test` のテストスイートを goesm で実行し、961 件中 898 件が通ります。詳しくは [docs/conformance.ja.md](docs/conformance.ja.md) を参照してください。[#2](https://github.com/goesm-dev/goesm/pull/2) [#5](https://github.com/goesm-dev/goesm/pull/5) [#10](https://github.com/goesm-dev/goesm/pull/10) [#16](https://github.com/goesm-dev/goesm/pull/16)

### ドキュメントと開発環境

- README で goesm を GopherJS、Go の WebAssembly 版、TinyGo と比較し、ARCHITECTURE.ja.md でコンパイラーの仕組みを説明しました。[#1](https://github.com/goesm-dev/goesm/pull/1) [#11](https://github.com/goesm-dev/goesm/pull/11) [#18](https://github.com/goesm-dev/goesm/pull/18) [#19](https://github.com/goesm-dev/goesm/pull/19)
- ライセンスは BSD-3-Clause です。`mise.toml` で、開発に使う Go、Node.js、Bun のバージョンを固定しています。[#4](https://github.com/goesm-dev/goesm/pull/4)
