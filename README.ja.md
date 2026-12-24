# koichiro

[English](README.md) · [简体中文](README.zh.md) · **日本語** · [Español](README.es.md) · [Português](README.pt.md) · [Français](README.fr.md) · [Deutsch](README.de.md)

**koichiro は、C/C++ のコードが宣言したメモリ安全性の規則を守っているかを検査します。** バッファを誰が所有するか、誰が解放するか、借用がいつまで有効かを、コードの横にコメントで書きます。koichiro はそれを静的に、すべての経路について確かめ、コードがコメントどおりに動くかを検査します。コンパイラではなく、ビルドは変えません。

**AI エージェントと C/C++ を書くために作りました。** [MCP サーバ](#ai-コーディングエージェントと使う-mcp)を通して、エージェントは書いたばかりの C/C++ を検査し、指摘が出た理由と直し方を確かめ、検査が何も報告しなくなるまで繰り返します。メモリ安全性は、書いた後のレビューではなく、エージェントが書く流れの一部になります。エージェントが書いた注釈は、koichiro が検査し続ける規則としてコードに残ります。

> ステータス: **v0.5.5**、開発初期段階です。インタフェース、注釈の語彙、
> JSON 出力は今後も変わる可能性があります。
>
> 0.3.4 までは **kenbi** という名前でした。

## 最初の例

[`demo/quickstart.c`](demo/quickstart.c):

```c
// @koichiro
#include <stdlib.h>
#include <string.h>

/* @mem app::buf { alloc: malloc, free: free } */

char *dup_name(const char *s) {
  char *p = malloc(strlen(s) + 1);
  if (!p) return NULL;
  strcpy(p, s);
  if (p[0] == '\0') return NULL;  /* leaks p */
  return p;
}
```

```console
$ ./koichiro demo/quickstart.c
demo/quickstart.c:8: error: leak: 'app::buf' allocated here is never freed or moved [LEAK]
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions, references
── checks over all functions ───────────────────
  functions analysed        : 1
                    checked  nothing to check  not checked
  ownership               1                 0            0
  bounds                  0                 1            0
  locks                   0                 1            0
  initialisation          0                 1            0
  tagged unions           0                 1            0
  references              0                 1            0
  nothing left unchecked    : 1 of 1  (100%)  ← every check ran or had nothing to look at
── koichiro coverage ───────────────────────────
  memory-relevant functions : 1
  GREEN (contracted)        : 0  (0%)  ← boundaries declared, modular-trust
  verified (no trust residue): 0  (0%)  ← whole closure covered
  adopted (@koichiro)       : 1  (100%)
  RED (needs fixing)        : 1  (separate from coverage — fix these)
  flows needing work        : 1 of 1
      dup_name  ← blocked by: its own findings
```

`@koichiro` はファイルを所有権の検査の対象にし、`@mem` は資源の種類とその確保・解放の方法を宣言します。早期 return を `{ free(p); return NULL; }` に直すと、`ok — no findings from the checks that ran` と出て、終了コードは 0 になります。`checked:` の行はすべての結果に付きます。指摘がないと言えるのは、そこに挙げた検査についてだけです。

表は、すべての関数をすべての検査について数えたものです。検査がその関数で実行された、その関数に検査が見る対象がない、対象があるのに検査が実行されなかった、の 3 つに分けます。`nothing left unchecked` は、どの検査についても前の 2 つに入る関数の割合です。検査が届いた範囲を示す数字で、合否には使いません。検査が実行された関数にも、指摘が出ていることはあります。

## ほかのツールとの違い

- **推測せず、宣言を確かめる。** koichiro はコードの意図を推測しません。注釈が宣言した内容と照らし合わせるので、指摘は怪しく見える形ではなく、書かれた規則からコードが外れている場所です。
- **証明できないものは GREEN にしない。** すべての経路で規則が守られていると示せない場所は指摘として報告し、koichiro が扱えない構文（後ろ向きの `goto` など）も飛ばさずに報告します。指摘のない結果は、koichiro が責任を持って示す結論です。
- **コードを動かさずに、すべての経路を調べる。** sanitizer やテストが見るのは実行された経路だけです。koichiro は、ループ、早期 return、`goto` による後始末、C++ の例外を含めて、すべての経路をたどります。
- **結果は毎回同じで、検査した範囲を示す。** 同じ入力には同じ出力を返し、結果には実行した検査、前提にした契約、指摘を抑えたすべての `@unsafe` を挙げます。
- **少しずつ導入できる。** 検査はそれぞれ個別に、ファイル・関数・ブロック単位で有効にできるので、既存のコードが一面赤になることはありません。

## AI コーディングエージェントと使う (MCP)

[MCP サーバ](mcp/README.md)は、検査の機能と、それを使って直すための材料をエージェントに渡します:

| | エージェントが受け取るもの |
|---|---|
| `check_memory_safety` | koichiro の指摘と、どの検査をどの関数に行ったかを示す要約。そのため「指摘なし」が「安全」と読まれることはない |
| `explain_finding` | 指摘コードまたは CWE 番号に対して、何が原因か、中途半端な修正ではなぜ直らないか、宣言する契約と合わせた修正版 |
| `check_configured_safety` | メモリ安全性以外の規則（`// @verify(profile)`、`--safety`）について、関数とその呼び出し先が、プロファイルの禁止する操作（ヒープ確保・再帰・ブロック）をしていないか。結果が何を前提にしているかも示します |
| `koichiro://annotations` | 注釈のリファレンス |
| `koichiro://patterns` | koichiro が受け入れる安全な C/C++ の形と、それが拒否する危険な形の対比 |

流れは 書く → 検査 → 説明を聞く → 直す → 再検査 で、終わりを決めるのはモデルではなく koichiro です。サーバは、注釈がすでに言っていることをコメントで繰り返さないようエージェントに指示します。注釈は検査されますが、コメントは検査されないからです。

[`demo/quickstart.c`](demo/quickstart.c) での流れと、サーバが実際に返した内容です（どの要約のあとにも koichiro の JSON 全体が続きますが、ここでは省いています）:

1. エージェントが `dup_name` を書き、`check_memory_safety` を呼びます:

   ```text
   koichiro: 1 error(s), 0 warning(s) across 1 file(s):
     demo/quickstart.c:8: error: leak: 'app::buf' allocated here is never freed or moved [LEAK]

   Scope — the result covers only this:
     - ownership, lifetime and null (`@koichiro`, or a file with no marker): checked in every function
     - NOT checked anywhere: bounds (`@spatial`); locks (`@threadsafe`); initialisation (`@initcheck`); tagged unions (`@typecheck`); references into managed storage (`@refcheck`)
     - all 1 function(s): every check either ran or had nothing to look at
     - verified (nothing taken on trust): 0 of 1 adopted memory-relevant functions
     - code the preprocessor excluded under these flags was not analysed
   ```

2. `LEAK` を指定して `explain_finding` を呼ぶと例が返り、最初の例は修正版で終わります:

   ~~~text
   # Fixing `LEAK`  (CWE-401 · ownership axis · contracts: @mem)
   Intent: free on every path, including early returns. Free obligation skipped on an early-return branch.

   ## A — what triggers it (RED)            …
   ## B — why a half-fix stays RED           …
   ## C — the fix (GREEN)
   ```c
   // @koichiro
   #include <stdlib.h>

   void CWE401_Memory_Leak__branch_early_return_02_fixed(int c)
   {
       /* @mem g::buf { free: free, owner: data } */
       char * data = (char *)malloc(100);
       if (data == NULL) { return; }
       /* FIXED: free on the early-return path too */
       if (c) { free(data); return; }
       free(data);
   }
   ```
   ~~~

3. 早期 return でも `p` を解放するように直し（`if (p[0] == '\0') { free(p); return NULL; }`）、もう一度検査します:

   ```text
   koichiro: no findings in 1 file(s) from the checks that ran. This is not a statement about anything outside the scope below.

   Scope — the result covers only this:
     - ownership, lifetime and null (`@koichiro`, or a file with no marker): checked in every function
     - NOT checked anywhere: bounds (`@spatial`); locks (`@threadsafe`); initialisation (`@initcheck`); tagged unions (`@typecheck`); references into managed storage (`@refcheck`)
     - all 1 function(s): every check either ran or had nothing to look at
     - verified (nothing taken on trust): 1 of 1 adopted memory-relevant functions
     - code the preprocessor excluded under these flags was not analysed
   ```

[`integrations/agent/`](integrations/agent/) には、Claude Code（`koichiro/SKILL.md`）、Codex 系のエージェント（`AGENTS.md`）、GitHub Copilot 向けに同じ内容の指示ファイルがあります。

設定方法は [`mcp/README.md`](mcp/README.md#configure-in-an-mcp-client) にあります。

## 検査する内容

検査はそれぞれ個別に opt-in します:

| 軸 | opt-in | 検査内容 |
|---|---|---|
| 所有権 / 寿命 | `@koichiro`（またはマーカーのないファイル） | use-after-free、double free、すべての exit でのリーク、use-after-move、誤った deallocator、ダングリングな return、借用と arena の寿命、宣言コントラクトと関数本体の照合、C++ の RAII owner、スマートポインタ、例外パス |
| null | 常時（`@nullable` / `@nonnull` と併用） | null かもしれない、または null と分かっているポインタのデリファレンス（flow-sensitive な narrowing 付き） |
| 境界 | `@spatial` | バッファに届く信頼できないインデックスやサイズには、存在し・十分で・オーバーフローしない境界チェックが必要。`@counted_by` と、宣言されたデータ構造不変条件（`@invariant` / `@maintains`） |
| 初期化 | `@initcheck` | すべてのパスで代入される前に読まれるローカル変数 |
| タグ付き共用体 | `@typecheck` + `@variant` | タグが証明されていない箇所で使われる共用体メンバ |
| 参照の有効性 | `@refcheck` + `@invalidates` / `@preserves` | バッファやコンテナの中を指すポインタ・参照・イテレータを、再確保や解放が起きうる呼び出しの後で使う |
| 参照カウント | 型に `@refcounted` | 取った共有はちょうど 1 回返され、最後の共有を返した後は使われず、保存されたポインタは共有を保ち、retain / release 関数は宣言どおりに動く |
| ロック | `@threadsafe` | ロックなしのアクセス、釣り合わないロック、宣言されたロック順序（AB-BA デッドロック） |
| 低レベル性質 | `--safety=project.json` | 呼び出し閉包内の禁止された効果、リソースの状態機械、スタックと呼び出しの深さ、メモリ領域、MMIO など。[設定による低レベル検証](#設定による低レベル検証--safety)を参照 |

関数の上に書いたマーカーは、その関数に付きます。下の数行以内に関数がないマーカーは、ファイル全体に
付きます。書いた位置に関係なくファイル全体を対象にするには、`file` を付けます: `// @koichiro file`、
`// @spatial file`、`// @refcheck file`。

libclang フロントエンドが実際の C / C++ を（`compile_commands.json` を読んで）typestate
エンジンへ lowering します。ループは有界不動点まで解析され、前方 `goto` クリーンアップ ラダー、
`break` / `continue`、`try` / `catch` はモデル化され、koichiro がモデル化できないものはスキップせずに
報告されます。出力はテキストまたは `--format=json` です。

## クイックスタート

ビルド済みバイナリを使う場合 —— Linux (x86-64)、macOS (Apple シリコン)、Windows (x86-64) 用を
[リリースページ](https://github.com/puffball1567/koichiro/releases)から入手できます:

```sh
# Debian / Ubuntu; for other systems see "OS 別 libclang インストール" below.
sudo apt-get install libclang1-14 libclang-common-14-dev
tar xzf koichiro-<version>-linux-x86_64.tar.gz
./koichiro-<version>-linux-x86_64/koichiro --version      # prints the libclang it found
./koichiro-<version>-linux-x86_64/koichiro path/to/file.c
```

アーカイブには `koichiro` の実行ファイル、C ライブラリ用の契約パッケージ、ライセンス文書が入っています。
置き場所は自由です。libclang は含まれません —— koichiro はシステムにあるものを使います。

Linux 用のバイナリには glibc 2.35 以降（Ubuntu 22.04、Debian 12）が必要です。それより古いシステム、
Intel の macOS、arm64 の Linux 用のビルド済みバイナリはありません。ソースからビルドしてください。
バイナリは Linux では libclang 14〜20、macOS では Homebrew の LLVM 18、Windows では LLVM 20 で
テストしています。Xcode とその Command Line Tools に付属する libclang は探す場所に含まれますが、
このテストの対象ではありません。

ソースからビルドする場合:

```sh
# Nim 2.2 or later: https://nim-lang.org/install.html
sudo apt-get install libclang1-14 libclang-common-14-dev
git clone https://github.com/puffball1567/koichiro
cd koichiro
nimble build -d:release
./koichiro demo/quickstart.c
```

## 必要環境

- **libclang** 14〜20: 共有ライブラリ（`.so` / `.dylib` / `.dll`）だけが必要で、koichiro の起動時に
  読み込みます。`clang-c` ヘッダは不要です。
- **clang の組み込みヘッダ**（`stddef.h`、`stdarg.h` など）。これらを include するファイルを
  libclang が解析するのに必要です。多くの clang/LLVM パッケージではライブラリと一緒に入りますが、
  Debian と Ubuntu では別パッケージ `libclang-common-N-dev` です。
- **Nim** >= 2.2（[インストール方法](https://nim-lang.org/install.html)）。ソースからビルドする
  場合のみ必要です。

### どの libclang が読み込まれるか

koichiro は、各システムのパッケージが使う名前と場所で libclang を探します。Linux では `libclang.so` と
`libclang-13..20.so`、macOS では Homebrew の LLVM・Xcode Command Line Tools・Xcode、Windows では
`PATH` と `C:\Program Files\LLVM\bin` です。自分で指定するには、環境変数 `KOICHIRO_LIBCLANG` に
ライブラリのパスを設定します:

```sh
KOICHIRO_LIBCLANG=/usr/lib/llvm-18/lib/libclang.so.1 koichiro file.c
```

`koichiro --version` は読み込んだ libclang を表示します。読み込めるものがない場合は、試した場所を
表示して終了します。組み込みヘッダは、読み込んだライブラリの隣の `lib/clang/<version>` から
取ります（コンパイル行に `-resource-dir` がある場合はそちらが優先されます）。ビルド時の
`-d:koichiroLibclang=...` は、そのビルドの既定値として引き続き使えます。

## ビルドとテスト

```sh
nimble build          # produces ./koichiro
nimble test           # mini-format engine suite (no libclang needed)
nimble testc          # libclang suite on real C / C++  (needs libclang)
nimble testsafety     # --safety suites (needs libclang and python3)
nimble testall        # everything

# or directly:
nim c -d:release -o:koichiro src/koichiro.nim
./koichiro path/to/file.c
./koichiro path/to/file.cpp
./koichiro tests/t01_double_free.mc       # mini-format
```

### OS 別 libclang インストール

**Ubuntu / Debian**
```sh
sudo apt-get install libclang1-14 libclang-common-14-dev
# libclang1-14 is the library; libclang-common-14-dev holds clang's builtin headers
# (stddef.h, stdarg.h, ...). Without them every file that includes one fails to parse, and
# koichiro reports it unanalysed (exit 2). Any version from 14 to 20 will do.
```

**Fedora / RHEL**
```sh
sudo dnf install clang-libs               # provides /usr/lib64/libclang.so.*
```

**Arch**
```sh
sudo pacman -S clang                      # /usr/lib/libclang.so
```

**macOS**（Homebrew LLVM、または Xcode Command Line Tools）
```sh
brew install llvm                         # found in its usual place
# A binary downloaded with a browser is quarantined; clear the mark once:
xattr -d com.apple.quarantine ./koichiro
```

**Windows**
```bat
:: Install LLVM from https://releases.llvm.org (C:\Program Files\LLVM is found by itself).
:: With the C++ standard library of Visual Studio 2022, use LLVM 19 or later: its headers
:: refuse an older clang.
koichiro.exe --version
```

## 使い方

```
koichiro [--format=text|json|sarif] [--compile-commands=PATH] [--project[=PATH]]
      [--baseline=PATH | --write-baseline=PATH] [--emit-contracts]
      <file> [more...] [-- <extra clang args>]
koichiro [--format=text|json] --safety=project.json
koichiro --version
```

- `koichiro --version` は koichiro のバージョンと、読み込んだ libclang を表示します。
- `*.c *.cc *.cpp *.cxx` → libclang フロントエンド（C か C++ かは拡張子で判定）。
- `*.mc` → mini-format。
- C/C++ ではパースフラグを `compile_commands.json` から取得します。
  `--compile-commands=PATH` で渡すか、ソースファイルから上方向に辿って自動検出します。
  `--` 以降は clang コマンドラインに追加されます。
- `compile_commands.json` の作成時には、対象プロジェクトのコードが実行されることがあります。CMake の
  configure は `CMakeLists.txt` を実行し、ビルドを記録するツールはそのビルドを実行します。信頼できない
  コードを調べるときは、隔離した環境で作成するか、ソースファイルを直接渡して必要なフラグを `--` の後に
  指定してください。直接渡した場合も、上位のディレクトリにデータベースがあれば使われます。使わせない
  ときは `--compile-commands=/dev/null` を付けます。[SECURITY.md](SECURITY.md) も参照してください。
- `--project[=compile_commands.json]` は、データベースに列挙されたすべての翻訳単位を解析します。
  各ファイルの findings はそのファイル固有のままです（注釈はファイルスコープで、解析も同様です）。
  これが加えるのは **閉包** です: 解析対象の別の単位で定義された関数へのコントラクト付き呼び出しは、
  その単位の判定に解決されます。そのため、依存閉包全体が解析済みかつ GREEN である GREEN は
  *verified* とみなされ、trusted frontier はプロジェクト内のどこでも定義されていないもの
  （バイナリで配布されるライブラリ、OS、FFI 境界）にまで狭まります。パスを省略すると、
  最初に与えたファイルから上方向に辿ってデータベースを探します。
- `--format=json` は安定したコードを持つ機械可読な findings を出力します（CI・
  エディタ・エージェント向け）。`--format=text`（デフォルト）は人間可読です。
- `--format=sarif` は、指摘を SARIF 2.1.0 のログとして出力します。GitHub の code scanning などが
  読める形式です。各指摘には行番号に依存しない指紋が付くので、周囲のコードが動いても同じ警告として
  追跡されます。
- `--write-baseline=PATH` は、その実行の指摘を記録します（終了コードは `0`）。`--baseline=PATH` を
  付けると、その記録にない指摘だけを報告し、終了コードもそれだけで決まります。記録済みの指摘は
  指摘のままで、出力には件数が表示されますが、すでに指摘のあるコードへ koichiro や新しい検査を導入する
  間の妨げにはなりません。照合は行番号ではなく、ファイル・コード・メッセージで行います。JSON では
  各指摘に `baseline: "new" | "known"`、SARIF では `baselineState` が付きます。
- `--safety=project.json` は、
  [設定による低レベル検証](#設定による低レベル検証--safety)で説明する設定済みの低レベル検査を実行します。
- 終了コード: `0` クリーン · `1` 問題あり · `2` 使用法 / パースエラー。

### CI で使う

出発点を一度記録してコミットし、以後の実行は新しく増えた指摘だけで失敗させます。

```yaml
- run: koichiro --format=sarif --baseline=koichiro-baseline.json --project > koichiro.sarif
- uses: github/codeql-action/upload-sarif@v3
  if: always()
  with:
    sarif_file: koichiro.sarif
```

指摘を直したら `koichiro --write-baseline=koichiro-baseline.json --project` を実行し直して、記録も一緒に
減らしてください。


## opt-in の単位: ファイル、関数、ブロック

`@koichiro` は規律の対象を示します —— その外側の findings は捨てられるので、導入は段階的に進められ、
一面が赤になることはありません。マーカーは直下にあるものに結び付きます:

```c
// @koichiro                    ← at the top of a file: every function in it
// @koichiro
void f(void) { … }           ← above a function: that function

void huge(void) {            ← a function too large to clean up at once
  …                          ← neutral, as in any unadopted function
  // @koichiro
  {                          ← above a block or an if/for/while/switch: that statement
    char *p = malloc(8);     ← checked
  }
  …                          ← neutral again
}
```

規律下のブロックは、それを含む関数を規律下に置く **わけではありません**: そうしたブロックは独立して
数えられて専用の行（`blocks adopted`）で報告され、採用済み関数の数に合算されることはありません。

## ライブラリ向けのコントラクトを配布する

コントラクトのオーバーレイはコメントだけのファイルです —— ライブラリと並べて公開することも、
koichiro を知らないライブラリのために利用者側が書くこともできます。いずれの場合も、受け取る側は
それが何を記述しているかを知る必要があるため、オーバーレイがそれを明示し、koichiro は検査できる
ものを検査します:

```c
// @contracts_for ImageMagick { version: 7.1.2-27, requires: MAGICKCORE_QUANTUM_DEPTH=16 }
// @allocator magick::mem { alloc: AcquireQuantumMemory, free_returns_null: RelinquishMagickMemory }
// @contract qsort { borrows: $1 }
```

- `requires:` はコンパイル行と照合して **検査** されます。これに矛盾するビルドはエラー
  （`CONTRACT_PACKAGE_MISMATCH`）です —— そのコントラクトは別のビルド向けに書かれたもので、
  約束している内容が成り立たない可能性があるからです。コンパイル行で決着しない条件は
  *unverified* として報告され、満たされたとは扱われません。
- `version:` は **宣言されたもの** として引き継がれます。koichiro はライブラリのバージョンをソースから
  読み取れず、読み取れるふりもしません。レポートには「version declared, not verified」と出ます。

`--format=json` はこれらすべて（`versionDeclared`、`requires`、`mismatched`、`unverified`、
`appliesToThisBuild` を持つ `contractPackages`）を含むので、利用者はコントラクト集合に依存する前に
それを信頼するかどうかを判断できます。

### コントラクト集合を公開する

`--emit-contracts` は、解析対象を検査する代わりに、そのコントラクトの *表面* を出力します ——
ライブラリが配布する形式で、別のツール（別のチェッカー、バインディング生成器、他言語の
フロントエンド）がライブラリのコメントを読み直さずに、呼び出し側にライブラリのコントラクトを
守らせられるようにするものです:

```sh
koichiro --emit-contracts --project=build/compile_commands.json > imagemagick.contracts.json
```

```json
{ "kind": "contract-set",
  "packages":  [ { "name": "ImageMagick", "versionDeclared": "7.1.2-27", "appliesToThisBuild": true, … } ],
  "resources": [ { "name": "magick::mem", "alloc": ["AcquireQuantumMemory", …],
                   "free": ["RelinquishMagickMemory", …], "freesFields": ["DestroyKernelInfo", …] } ],
  "contracts": [ { "function": "DestroyKernelInfo", "effect": "@frees", "param": "$1",
                   "declaredBy": "overlay", "implementationSeen": true, "status": "verified" } ] }
```

`resources` は alloc → free の語彙です: deallocator だけを知らされた利用者には、そもそもどの呼び出しが
義務を渡してきたのかが分かりません。また、すべてのコントラクトは、その背後の実装についてこの実行で
確立された `status` を持ちます。「コントラクトが宣言されている」を「実装が検査された」と読めては
ならないからです:

| `status` | 実行で確立されたこと |
|---|---|
| `declared` | ここに実装がない（プロトタイプ、または外部から書かれたコントラクト）—— **何も検証されていない** |
| `unchecked` | 本体はあるが `@koichiro` の下にない: koichiro はそれを検査していない |
| `red` | 本体は `@koichiro` の下にあり、自身のコントラクトに矛盾する —— 依存してはならない |
| `green` | 検査済みでクリーン。ただし信頼に依存している（カバーされていないコントラクト付き callee、または `@unsafe`） |
| `verified` | 検査済みでクリーン。コントラクト付きの閉包全体も同様: 残余なし |

公開は検査ではありません: コードに findings があってもドキュメントは出力され、終了コードは 0 です。
findings は通常の `koichiro` 実行で確認してください。

## 「GREEN」と「verified」は別の答え

注釈は証明ではなく、カバレッジ結果もそのことを示します:

| | 意味 |
|---|---|
| `GREEN (contracted)` | 境界が宣言されている —— 依拠するコントラクトを *前提とすれば* 安全 |
| `verified` | コントラクト付き依存閉包の全体もカバーされている: 信頼に委ねたものがない |
| `trusted frontier` | GREEN が現在依拠している、カバーされていない callee —— これらをカバーすれば閉じる |
| `@unsafe vouches` | koichiro が検査できなかった内容を作者が表明した箇所。それぞれ、抑制した指摘のコード付き |

`verified` は `GREEN` の真部分集合です。カバーされていない callee にコントラクトを宣言すると、関数は
RED から GREEN に移り、その callee は trusted frontier に載ります。実際に finding を抑制している
`@unsafe` は、関数を GREEN のままにしつつ、箇所を明示したうえで恒久的に `verified` から外します。
したがって、koichiro が検証できない操作が、誰かが注釈を付けたという理由で verified と読めることは
決してありません。これらはすべて `--format=json`（`green`、`verified`、`trustedFrontier`、
`unsafeVouches`、およびエントリポイントごとの `flows` とその `blockers`）に含まれます。

```sh
koichiro --compile-commands=build/compile_commands.json src/img.c
koichiro --project=build/compile_commands.json          # the whole project, one closure
koichiro --emit-contracts src/*.c                       # publish the contract set instead
koichiro --format=json src/*.c
koichiro foo.cpp -- -Iinclude -DDEBUG
```

JSON ドキュメントは `{ "version", "tool", "findings": [ { "file", "line",
"code", "severity", "message" } ], "coverage", "scope" }` の形式です。コードは安定しており、順序は
決定論的です。読み取り / パース失敗は `PARSE_ERROR` の finding として現れます。
`scope` は、解析したファイルごとに、どの検査がどの関数で動いたかを示します。`ownership`・`bounds`・`locks`・
`initialisation`・`taggedUnions` のそれぞれについて、`mode` が `file`（すべての関数）、`functions`（一部の関数。
対象外の関数は `unchecked` に名前が入ります）、`off` のいずれかになり、ほかに検査対象外の関数の中で `@koichiro`
が採用したブロックも示します。finding のないファイルは、この範囲の中でだけ問題がないという意味です。テキスト出力では
各ファイルの下に表示します。

## 注釈

リソースはコメントで宣言し、スコープ付きでプロジェクト一意な名前で参照します。
義務（obligation）は変数ではなく *確保*（その「origin」）に属します。コピーはそれを
別名参照し、内部ポインタはそこから派生し、`free` / move が義務を履行します。
分岐は健全に合流します（合流後にある状態が起こりうるのは *いずれかの* パスで
起こりうる場合 —— 片方のパスだけで free すると、もう片方ではリークが残る）。

```c
/* @mem demo::buf { size: n, free: free, owner: p } */
char *p = malloc(n);     // alloc of demo::buf (p is the owner)
char *r = p + 16;        // interior pointer — inferred, must not be freed
consume(p);              // use
sink(p);  // @move demo::buf   — obligation transferred out; p is now moved-from
```

- **確保**: 右辺が `malloc` 系または C++ `new` の初期化 / 代入が、対象変数に義務を束ねる。
- **解放**: `free(p)` または C++ `delete` / `delete[] p`。
- **内部ポインタ**: `p + off` は同じ origin への内部ポインタを派生する。
- **別名**: `q = p` は `q` を `p` の origin の別名にする。
- **copy**: 代入上の `// @copy <resource>` は *ディープ* コピーを表す —— 単なる別名で
  はなく、独自の義務を持つ新たな独立した所有オブジェクト。
- **move**: `// @move` を伴う行の呼び出しは義務を外へ移譲する。
  代入や初期化（`y = x;  // @move`）では、代入先がオブジェクトを引き取り、`x` という名前は
  手放される。その後 `x` を使うと `USE_AFTER_MOVE`。
- **unsafe**: 行上の `// @unsafe` はその行を隔離する —— そこの findings は抑制される
  （あなたが責任を負う）。何もカバーしない `@unsafe` は、未使用の lint-disable のように
  `STALE_UNSAFE` として報告される。
- **null 安全**: 宣言上の `// @nullable`（または `@nonnull`）はポインタが null になり
  うるかを表す。nullable なポインタを null チェック（`if (p)`、`if (p != NULL)`、早期
  `return`）なしでデリファレンスすると `NULL_DEREF` —— `Option<T>` の規律で、分岐
  narrowing による flow-sensitive な検査。
- **frees コントラクト**: 関数の上の `// @frees(param)` は、その引数を解放することを
  宣言する。呼び出し側はその呼び出しを解放として扱い（double-free / leak と合成される）、
  関数自身の本体も検査される —— 実際にそのパラメータを解放しなければ
  `CONTRACT_NOT_HONORED`（宣言した意図 vs 実装。注釈のないツールでは検査できない）。
- **must-use 戻り値**: 関数の上の `// @must_use` は、その結果が消費されなければならない
  ことを宣言する。値が捨てられる呼び出し（代入 / return / 受け渡し / 検査されない裸の文）は
  `UNUSED_MUST_USE` —— 無視されたエラーコードやリークした確保に対する `#[must_use]` の規律。
- **排他引数**: 関数の上の `// @unique(param)` は、呼び出しの間、`param` が指すオブジェクトに
  他の引数からは届かないことを宣言します（C の `restrict` が約束し、コンパイラが検査しない内容
  です）。呼び出しごとに、その引数を他のすべてのポインタ引数と比べます。同じオブジェクトなら
  `UNIQUE_ALIASED`、別物だと示せない組は `UNIQUE_UNPROVEN` です。別の変数、同じ構造体の別の
  メンバ、呼び出し側で行った別々の確保、呼び出し側自身が `@unique` と宣言した引数は別物として
  扱われます。本体で、そのポインタやそのコピーを呼び出しより長く残る場所へ保存すると
  `UNIQUE_ESCAPES` です。
- **呼び出しの後は手放す**: `@borrows(param)` と `@unique(param)` は、どちらも「呼び出しが
  終わった後はそのポインタを誰も持っていない」という約束で、本体がそれを守っているかを検査します。
  ポインタやそのコピーを大域変数、フィールド、別のポインタ経由で保存すると `BORROW_ESCAPES` /
  `UNIQUE_ESCAPES` です。同じ約束（`@borrows` か `@unique`。その関数の本体でも同じ検査をします）を
  宣言していない引数へ渡した場合も同じです。C ライブラリの読み書き関数（`memcpy`、`strlen`、
  `printf` など）と宣言済みの解放関数は既知として扱います。

### Goto ボキャブラリ（任意 —— goto の構造化された意図を宣言する）

一般的な前方 goto は自動的にモデル化される（注釈不要）: 前方クリーンアップ ラダー
（`if(!p) goto fail; … fail: free()`）は join-merge で解析され、ループ / switch から
クリーンアップ ラベルへの前方 goto は許容される。*後方* goto ループ、ネストした
ラベルへのジャンプ、計算 goto は拒否されたまま（`UNSTRUCTURED_GOTO`）—— 拒否による
健全性。任意のボキャブラリで goto の構造化された意味を宣言すると、koichiro はそれを
モデル化し、形状を相互検査する:

- ラベル上の `// @goto_noreturn` は非復帰の終端（abort / exit / longjmp）を表す:
  そこに到達するパスは終了するので、まだ所有している義務は履行されたとみなされる ——
  abort パスはリークではない（エラー abort パスでの偽リークを抑制）。
- ラベル上の `// @goto_finally` はクリーンアップ収束ファネルを表す。opt-in の
  single-funnel 規律: リソースをまだ所有したまま、ファネルを *経由せず* に出る exit は
  `FINALLY_BYPASSED`（`goto <funnel>` で解放をそこで行わせる）。収束点での merge の
  完全性は通常の推論解析どおり。
- goto 上の `// @goto_backward` はそれをループ back-edge として宣言する: 単純な goto
  ループは拒否される代わりに do-while に再構成され、有界不動点で解析される
  （イテレーション跨ぎのハザードが捕捉される）。

### 境界（`@spatial`）

関数の上またはファイルレベルの `// @spatial` は、そのスコープで境界の軸を有効にします。バッファを
インデックスする、または `memcpy` などの書き込みサイズを決める信頼できないスカラー引数には、パス上に
境界チェック —— `if` ガード、ループ条件、`% n`、クランプ、マスク —— が存在しなければならず、
なければ `UNVALIDATED_INDEX` / `UNVALIDATED_SIZE` です。チェックはバッファをカバーしなければならず
（存在しても緩すぎれば `INAPPROPRIATE_BOUND`）、符号付きインデックスには `i >= 0` も必要で
（`INDEX_MAYBE_NEGATIVE`）、ガードの算術はラップしてはなりません: 符号なしの `i` に対する
`i + 4 <= n` は認められず、`n >= 4 && i <= n - 4` は認められます。koichiro はパス上のチェックを
探すのであって、チェックを取り除くことはありません。

koichiro が添字や長さとして読めるのは、変数に定数を足し引きした形（`buf[i]`、`buf[i + 1]`、
`buf[i++]`、`*(p + i)`）、定数、`x % K` / `x & K` です。それ以外（積、関数呼び出し、変数どうしの
演算、入れ子の読み出し）はチェックと対応づけられないため報告されます。値を変数に入れ、その変数を
境界チェックしてください。定数の添字や長さもバッファのサイズと照合されます。サイズが可変の
バッファ（`malloc(n * …)` に対する `buf[0]`）では、経路上のチェック（`if (n >= 1)`）か、宣言した
`@invariant(n >= 1)` によって、サイズが足りることを示す必要があります。

- 関数の上の `// @counted_by(<buf>: <len>)` はポインタ引数にサイズを与えます。フィールド
  （`b->buf: b->cap`）やリングバッファのマスク（`b->mask + 1`）としても指定できます。
- `// @invariant(<field> <rel> <size>)` はデータ構造の不変条件を宣言します（例:
  `parser->toknext <= num_tokens`）。そのフィールドは保護され、それへの書き込みはすべて
  `// @maintains(...)` を必要とし、koichiro がそれを検証します（`UNGUARDED_INVARIANT_WRITE`、
  `INVARIANT_NOT_MAINTAINED`）。そのフィールドで抑えられたインデックスは、この関係を通じてカバーされます。
- 関数の上の `// @invariant(<param> >= <K>)` や `// @invariant(<param> <rel> <param>)` は、
  本体が引数について仮定することを宣言します（`@invariant(n >= 2)`、`@invariant(next <= num)`）。
  koichiro は `@spatial` のコードにあるすべての呼び出しでこれを検証します。引数が条件を満たすことを、
  経路上のチェック、定数、または呼び出し側自身が宣言した不変条件で示せなければ、その呼び出しは
  `INVARIANT_NOT_MAINTAINED` です。

### 管理された記憶域への参照（`@refcheck`）

- 関数の上またはファイルレベルの `// @refcheck`: 他のオブジェクトが管理する記憶域の中を指すポインタ、
  参照、イテレータ、ビュー（`p = buf->data`、`&v[0]`、`v.begin()`、`s.c_str()`）を持つローカル変数を、
  経路ごとに追います。その記憶域を再確保または解放しうる呼び出しの後で使うと、呼び出しがそう宣言
  されているか既知の場合（`realloc`、`free`、標準コンテナ自身のメソッド）は `REF_INVALIDATED`、
  オブジェクトへの書き込み可能なポインタや参照を受け取りながら何も宣言していない場合は
  `REF_UNPROVEN` です。呼び出しの後でポインタを取り直してください。
- 追う対象: ポインタ・参照・イテレータの変数、ポインタのメンバを持つ構造体やクラスの値（スライスや
  カーソル。関数の戻り値や、そのコピー）、ビュー（`string_view`、`span`。部品から組み立てた場合も
  含む）、ローカルの構造体のメンバやローカル配列に入れたポインタ（メンバも配列の要素も
  個別に追います。定数でない添字で触れた要素は、どの要素でもありうるものとして扱います）、そしてクロージャです。ラムダは、値でキャプチャしたもののコピーを持ち、参照でキャプチャ
  したものは本体の実行時に読みます。本体は、クロージャが使われる場所ごとに読まれます。
- 関数の上の `// @invalidates(...)` は、その関数が再確保または解放しうるものを宣言します。引数
  （メソッドは `this`）と大域変数を名前で挙げ、何もなければ括弧の中を空にします（ライブラリには
  `@contract` ブロックの `invalidates:`）。宣言は完全なものとして扱います。挙げたもの以外には
  何もしない、という意味で、本体はそれに照らして検査されます。挙げていないものを解放・再確保する、
  またはそうしうる関数を呼ぶと `REF_NOT_PRESERVED` です。`// @preserves(param)` は、1 つの引数に
  ついて同じことを宣言します。何も宣言していないプログラム内の関数は、渡されたかどうかに関係なく
  （大域変数や、同じオブジェクトを指す別のポインタを通じて）、ポインタの先のどの記憶域も再確保
  しうるものとして扱います。その呼び出しをまたいで持ったポインタは `REF_UNPROVEN` です。`const` の
  引数は保証になりません。C ライブラリの関数は既知です。
- 再確保されるオブジェクトは、別のポインタが指しているオブジェクトかもしれません。
  `f(struct Buf *a, struct Buf *b)` の中で、`a` の中を指すポインタは、`b` を再確保する呼び出しを
  またぐと安全ではありません。大域変数の指す先を再確保する呼び出しも同じです。関数の上の
  `// @distinct(a, b)` は、挙げた引数や大域変数が別々のオブジェクトであることを宣言し、呼び出し
  ごとに検査されます。同じオブジェクトを渡すと `DISTINCT_ALIASED`、別物だと示せない組は
  `DISTINCT_UNPROVEN` です。その関数だけが持つ記憶域（ローカル配列、ローカルのコンテナ）には、
  呼ばれる関数から届きません。
- 関数の上の `// @returns_into(param)` は、戻り値が `param` から届く記憶域の中を指すことを宣言します。
  呼び出し側が受け取ったポインタは、オブジェクトから直接読んだポインタと同じように追われます
  （`// @returns_into()` はどの引数の中も指さないという宣言。`@contract` ブロックでは `returns_into:`）。
  そのようなポインタを宣言なしで返す関数は `REF_RETURN_UNDECLARED` です。何も宣言していない関数の結果をそのまま返すと `REF_RETURN_UNPROVEN` です（呼び出し先に宣言してください）。同じ実行で参照の検査を受ける呼び出し先は自身の宣言で検査されるので、宣言がなければ引数のどれも指さない結果として扱われます。何も宣言していない関数の
  戻り値は、ポインタ引数のどれかが持つ記憶域の中を指すかもしれないものとして扱い、その引数が
  無効化された後で使うと `REF_UNPROVEN` です。`strchr` や `memcpy` などは、引数のブロックの中を指す
  ポインタを返すものとして既知です。

### 参照カウント（`@refcounted`）

メモリをどう管理するかはプログラムが決めることで、koichiro は選ばれた規律が守られているかを
検査します。参照を数えて共有する型は、型の定義のそばで一度だけ宣言します。

```c
// @refcounted Buf { count: refs, retain: buf_retain, release: buf_release }
typedef struct Buf { int refs; int len; } Buf;

// @owns
Buf *buf_new(int len);          /* 呼び出し側が共有を 1 つ受け取る */
void buf_retain(Buf *b);        /* 共有をもう 1 つ取る */
// @frees(b)
void buf_release(Buf *b);       /* 1 つ返す。0 になれば解放 */
```

ポインタを持つ者はそれぞれ*共有*を 1 つ持ちます。koichiro は、各関数が持つ共有を、その関数の
すべての経路について追います。

- 共有は、retain 関数の呼び出し、`@owns` 関数の戻り値の受け取り、`@frees` / `@moves` と宣言
  された引数として受け取ることで得られます。release 関数の呼び出し、ポインタの保存（以後は
  保存先が共有を持つ）、`@frees` / `@moves` の引数への引き渡し、`@owns` 関数からの返却で
  手放します。それ以外の引数は借用で、呼び出しの間は呼び出し側の共有がオブジェクトを生かします。
- 持っていない共有を手放すと `COUNT_OVER_RELEASE`（保存・引き渡し・返却の場合は
  `COUNT_NO_SHARE`）、関数を抜けるときに持ったままなら `COUNT_LEAK`、オブジェクトを生かして
  いるものが分からない状態で使うと `COUNT_USE_AFTER_RELEASE` です。保存先から読んだポインタに
  共有は付いてきません。保存先の共有を解放しうる次の呼び出しまでは使えますが、別の関数に
  渡すには先に共有を取る必要があります。
- 保存されたポインタは共有を持っています。まだポインタを持っているかもしれない場所への代入は
  `COUNT_SLOT_OVERWRITTEN`、解放した後にポインタを残したままにすると `COUNT_SLOT_DANGLING`
  です。差し替える前に古いポインタをローカル変数へ読み出す書き方と、`dst = src; src = NULL;`
  は移動として追います。
  ポインタを置いている領域そのものを解放する（`h->buf` を残したまま `free(h)` する）と、同じように
  共有が失われるので `COUNT_LEAK` です。先に各ポインタを解放してください。配列やテーブルの要素は、
  ループで 1 つずつ解放していれば解放済みとして扱います。ループがすべての要素に届くかどうかまでは
  koichiro は検査しません。C++ の `delete` と `delete[]` も同じ扱いです。自前のデストラクタを
  宣言しているクラスは、そのデストラクタでメンバの共有を手放すものとし、デストラクタの側を検査します。
- retain 関数と release 関数は宣言と突き合わせます。増やすのはちょうど 1 回
  （`COUNT_RETAIN_MISMATCH`）、減らすのもちょうど 1 回で、減らした結果が 0 だと分かった
  ところでだけ解放すること（`COUNT_RELEASE_MISMATCH`）。最初のカウントはオブジェクトを確保
  する関数が設定します。それ以外のカウンタへの書き込みは `COUNT_DIRECT_WRITE`、共有されて
  いるオブジェクトの直接の解放は `COUNT_DIRECT_FREE` です。宣言の `destroy: f` は、0 に
  なったときに release 関数がオブジェクトを渡す補助関数を指します。
- 通常のカウンタとアトミックなカウンタ（`atomic_fetch_add` / `atomic_fetch_sub`、`__atomic_*`
  と `__sync_*` のビルトイン）を読み取ります。C++ のメンバ関数（`p->AddRef()`、`delete this`）
  も同様で、`new` したオブジェクトはクラスが与えるカウントから始まります。
- 追えないものは `COUNT_UNPROVEN` で、無害とは仮定しません。本体も契約もない関数に渡された
  ポインタ、アドレスを取られたポインタ、丸ごとコピーされた保持側（`*dst = *src`、`memcpy`）、
  後ろ向きの `goto` がこれに当たります。

### 初期化（`@initcheck`）とタグ付き共用体（`@typecheck`）

- 関数の上またはファイルレベルの `// @initcheck`: 初期化子なしで宣言されたスカラーまたはポインタの
  ローカル変数は、読まれる前にすべてのパスで代入されなければならず、そうでなければ `USE_OF_UNINITIALIZED`。
- `// @typecheck` と、共用体メンバごとの `// @variant(<member>: <tag> == <value>)`: タグが証明されて
  いない（`if (n->tag == 1)`、またはタグに対する `case 1:`）パス上でメンバを使うと `TYPE_CONFUSION`。

### C++

`// @raii`（または `// @raii(Name)`）は、デストラクタが所有物を解放するクラスを示し、koichiro は
デストラクタが実際に解放することを検査します。コンストラクタ本体、そのメンバ初期化子リスト、
デフォルトメンバ初期化子のいずれかで確保したメンバを、クラス自身のデストラクタが解放しなければ
`LEAK` です（デストラクタを書かない、または `= default` にすると、何も解放しないコンパイラ生成の
ものになります）。別のファイルで定義されたコンストラクタを持つクラスのデストラクタは、解放すべき
ものが見えないため `RAII_CONSTRUCTOR_ELSEWHERE` です。独自のコピー操作を持たないそのようなクラスをコピーすると
`MISSING_COPY_CONTROL`、コピー元を読む前に解放する `operator=` は `SELF_ASSIGN_UNSAFE` です。
派生クラスのオブジェクトを、仮想デストラクタを持たない基底クラス経由で `delete` すると `DELETE_NONVIRTUAL_BASE` です。
`std::unique_ptr` / `std::shared_ptr`、`std::move`、`.get()` / `.release()` / `.reset()`、
ラムダ、例外パス（`LEAK_ON_THROW`、`try` / `catch`、`noexcept` / `// @nothrow`）がモデル化されます。
移動された後のオブジェクトが何を保持しているかは言語では決まっていないので、`std::string`、コンテナ、
プログラム自身のクラスのいずれでも、代入し直す前に読むと `USE_AFTER_MOVE` です（標準ライブラリの
クラスでは `clear()` も代入し直しとして扱います）。移動後の状態を自分で定義しているクラスは
`// @valid_after_move`（または `// @valid_after_move(Name)`）で宣言します。koichiro はこの宣言を、
クラスの移動コンストラクタと移動代入に照らして確かめます。確かめられない宣言は効果を持たず、
`VALID_AFTER_MOVE_NOT_ESTABLISHED` が理由を示します。単純なデータ構造体は移動しても値が残るので、
対象外です。
完全なリファレンスは MCP サーバが `koichiro://annotations` として提供しています
（[ソース](mcp/src/annotations.ts)）。

### 非局所ジャンプ（`setjmp` / `longjmp`）

`longjmp` は、その後ろを何も実行せずに関数を抜けます。後始末のコードも、C++ のデストラクタも
実行されません。koichiro は `longjmp` / `siglongjmp` の呼び出しをそうした出口として、
`// @longjmps` を宣言した関数の呼び出しをそうなりうる出口として扱います。

- そこでまだ保持している生の所有者は `LEAK_ON_LONGJMP` です。
- C++ では、スコープ内にある自明でないデストラクタを持つオブジェクトは
  `LONGJMP_SKIPS_DESTRUCTOR` です（C++ ではこのジャンプは未定義動作です）。デストラクタが
  自明かどうかは clang に問い合わせるので、`std::string` は報告され、`std::array<int, 3>` は
  報告されません。
- 直接、または `@longjmps` の callee を通して longjmp に到達しうるのに、自身は `@longjmps` を
  宣言していない関数は `UNDECLARED_LONGJMP` です。こうして宣言はすべての呼び出し元へ伝わります。

編集できないライブラリの関数は、overlay ヘッダで名前を指定して宣言します:
`// @longjmps(png_error)` または `// @contract png_error { longjmps }`。

条件式全体が setjmp である `if` と `switch` は、`b` への longjmp が着地する場所です。
`if (setjmp(b))`、`!setjmp(b)`、`setjmp(b) == 0` / `!= 0`、`switch (setjmp(b))` の形を扱います
（`switch` では case 0 が最初の戻り、それ以外の case がジャンプの着地先です）。関数のどの深さに
あってもかまいません。`b` へ飛びうる呼び出しは、どれも着地先へ入る経路です。koichiro はそれらすべての
経路から、着地先とその後ろを解析します。どれか一つの経路で解放が合わなければ、ほかの経路と同じように
報告します。たとえば、すでに解放した後で飛ぶと `DOUBLE_FREE` になります。ジャンプが戻るのは、
それより前に実行された setjmp です（ソース上で前にあるもの、または両方を囲むループの中で後ろに
あるもの）。そうした setjmp が必ず実行済みとは言えない場合（`if` ブロックの中の setjmp や、
ループの1回目）は、ジャンプが関数から抜ける可能性もあるので、出口としても検査します。
ジャンプが `b` へ向かうかどうかは、宣言された jmp_buf で判断します。宣言は式で書き、`$N` または
引数名が呼び出しの実引数を表します:

```c
/* @contract png_error { longjmps: png_jmpbuf($1) } */   // overlay ヘッダに
// @longjmps_to(parse_fail)                               // 宣言の直前に
```

別のバッファへのジャンプは、関数から抜ける経路として扱います。バッファを宣言していないジャンプは
`UNKNOWN_LONGJMP_TARGET`、宣言したバッファへ本体が飛んでいなければ `LONGJMP_TARGET_MISMATCH`
です。`volatile` でなく、setjmp からジャンプまでの間に変更され、再び代入される前に
ジャンプが通る経路（着地側の分岐の中でも、その後でも）で読まれる局所変数は
`SETJMP_CLOBBERED` です（そこでの値は不定です）。これ以外の形の setjmp（式文、ループの
条件、代入、`try` ブロックの中）は `UNSUPPORTED_SETJMP` です。

### 並行性注釈（`@threadsafe` の下では検証、その外では advisory）

`@threadsafe` スコープ（関数またはファイル）では、これらはロック保持 typestate パスによって
default-red で **検証** されます:

- `// @guarded_by(<field>: <lock>)`（関数に付ける）または `// @guarded_by(<lock>)`（構造体メンバに
  付ける）: ロックの保持が証明されないアクセスは `UNGUARDED_ACCESS`。ガードされたフィールドの
  アドレスを取ると `GUARDED_ESCAPE`。
- ロックも持つ構造体のフィールドで、何も宣言されていないものは `UNDECLARED_SHARED_FIELD`。
  `@guarded_by` を宣言するか、共有前に書いて以後は読むだけなら `// @set_once` を宣言します
  （以後の書き込みは `SET_ONCE_WRITTEN`）。ロック、条件変数、アトミック、`const` のフィールドに
  宣言は要りません。
- `// @unshared(<引数>)`（関数に付ける）: 呼び出しの間、他のスレッドはそのオブジェクトに到達できません
  （初期化中、または破棄中）。そのためフィールドにロックは要りません。すべての呼び出し元を検査し、
  共有されている可能性のあるオブジェクトを渡すと `NOT_UNSHARED` です。宣言を信用するのではなく追跡します。
  呼び出し側で作ったオブジェクトは、どこかに格納するかスレッドに渡すまではその関数だけのもので、渡した
  スレッドがすべて join されれば元に戻ります（`pthread_create` / `pthread_join`、スレッドの配列も可）。
- アドレスを渡したスレッドがまだ動いている可能性があるうちに、ローカル変数を使うか `return` すると
  `LENT_TO_THREAD` です。
- ロックを持たない構造体と、どのスレッドからも届く変数は、宣言がなければ `UNDECLARED_SHARED_DATA`
  です（型と関数ごとに1回）。ロック下で使うコードを `// @lock_start(<名前>: <ロック>)` と
  `// @lock_end(<名前>)` で囲むと、そこで使うデータはそのロックで守ると宣言したことになり、ファイル内の
  他の場所でも検査します。まとめて解析したファイル同士も照合し、同じデータに違う名前、または同じ名前に
  違うロックがあれば `LOCK_SECTION_MISMATCH` です。名前を省くときは `// @lock_start(<ロック>)` …
  `// @lock_end(<ロック>)` と書きます。
- その構造体や変数に `// @confined` を付けると、一度に1つのスレッドだけが使うという宣言になります。
  スレッドに渡している間や他から見える場所に格納した後に使った場合、また呼び出し関係から複数のスレッドが
  変数に届くと分かる場合は `CONFINED_SHARED` です。注釈を付けられない構造体は `// @confined(<名前>)` で
  指定します。
- 単純なポインタ（`int *p`）は、取り出し元と同じ保護を受けます。`@guarded_by` のフィールドから取れば同じ
  ロックが必要で、`@set_once` のフィールドから取れば読むだけです。`@guarded_by` のロックには、グローバル
  変数や `@lock_class` も指定できます。
- ロックの釣り合い: `LOCK_LEAKED` / `DOUBLE_LOCK` / `UNLOCK_WITHOUT_LOCK` / `LOCK_NOT_FOLLOWED`。
- `// @acquires(<lock>)` / `// @releases(<lock>)`: 本体で検証され（`LOCK_NOT_ACQUIRED`）、
  呼び出し箇所で消費される。callee 上の `// @requires_lock(<lock>)`: `REQUIRED_LOCK_NOT_HELD`。
- `// @lock_order(<a> < <b>)`: `LOCK_ORDER_VIOLATION`（AB-BA デッドロック —— Rust が与えない保証）。
  矛盾する宣言は `LOCK_ORDER_CONFLICT`。`// @lock_class(<X>)` はロックの同一性に名前を付け、
  関数やファイルをまたいで順序とコントラクトを対応させる。同じクラスの 2 つのインスタンスには
  正準順序が必要（`SAME_CLASS_NO_ORDER`）。
- 関数ポインタ上の `// @calls(<fn>, ...)`: その宣言された呼び出し先。ロック下での未宣言の間接呼び出しは
  `UNDECLARED_INDIRECT_CALL`、集合外の代入は `UNDECLARED_FN_TARGET`。

`@threadsafe` スコープの外では、koichiro はこれらをパースして `severity: "advisory"`
（`GUARDED_BY`、`REQUIRES_LOCK`、`ACQUIRES`、`RELEASES`、`LOCK_ORDER`）で出力します。
**advisory な findings は決してビルドをゲートしません** —— それらは AI / 人間レビュアー向けの
ディレクティブです。`// @llm <freeform>` → `LLM_REVIEW` は、レビュアーに何を確認すべきか伝える
自由記述の指示です。

### mini-format（エンジン用フィクスチャ）

```
@mem <scoped::name> { size: <id>, free: <id>, owner: <id> }
alloc <var> <resource> | copy <dst> <src> | interior <dst> <src> <off>
use <var> | free <var> | move <var> | if / else / endif
```

## 現在の検出項目

決定論的（`error` / `warning`）: `DOUBLE_FREE`、`USE_AFTER_FREE`、
`USE_AFTER_MOVE`、`LEAK`、`FREE_INTERIOR`、`MOVE_INTERIOR`、`FREE_AFTER_MOVE`、
`MOVE_AFTER_FREE`、`DOUBLE_MOVE`、`WRONG_DEALLOCATOR`、`NULL_DEREF`（null かもしれない
ポインタのもの、および —— 別に区別して —— koichiro が null だと分かっているポインタのもの:
`free(p); p = NULL; *p`、または NULL を返すと宣言された解放の後の読み出し）、
`CONTRACT_NOT_HONORED`、`OWNED_RETURN_UNPROVEN`、`UNUSED_MUST_USE`、`DANGLING_RETURN`（ローカルへのポインタ /
解放済みポインタの return）、`BORROW_FREED`（`@borrows` / arena オブジェクトを個別に
解放）、`BORROW_OUTLIVES_OWNER`（owner / arena が消えた後の使用）、
`UNCONTRACTED_ESCAPE` / `UNCONTRACTED_RELEASE`（所有ポインタが、所有権コントラクトを
宣言しない callee / release 境界を越える —— default-red の規律）、
`UNSTRUCTURED_GOTO`（koichiro がモデル化を拒否する後方 / ネスト / 計算 goto）、
`LOOP_FIXPOINT_LIMIT`（解析が反復上限内で収束しないループ。不完全な見え方から判定せず拒否する）、
`LEAK_ON_THROW`（C++: nothrow 保証のない callee —— または素の `new` —— が巻き戻しうる箇所で
生の owner がまだ保持されている。RAII owner は対象外で、`noexcept` / `@nothrow` /
`-fno-exceptions` が証明となる。`try` 内では巻き戻しによる exit はハンドラに着地し、
ハンドラはその合流点から検査される）、
`LEAK_ON_LONGJMP` / `LONGJMP_SKIPS_DESTRUCTOR` / `UNDECLARED_LONGJMP`（`longjmp` しうる呼び出しの
時点でスコープに残る生の所有者、C++ では自明でないデストラクタを持つオブジェクト。`@longjmps` を
宣言せずに longjmp に到達しうる関数）、`UNKNOWN_LONGJMP_TARGET` / `LONGJMP_TARGET_MISMATCH`（jmp_buf が未宣言、または宣言と異なる
ジャンプ）、`SETJMP_CLOBBERED`（longjmp の着地点で読まれる volatile でない局所変数）、
`UNSUPPORTED_SETJMP`（koichiro がモデル化しない形の `setjmp`）、
`FINALLY_BYPASSED`（所有したまま出る exit が、宣言された `@goto_finally` ファネルを迂回する）、
`BORROW_ESCAPES`（本体が `@borrows` のポインタを保存する、または保存しうる関数へ渡す）、
`DISTINCT_ALIASED` / `DISTINCT_UNPROVEN`（`@distinct` と宣言されたのに同じ、または同じかもしれない
オブジェクト）、
`COUNT_OVER_RELEASE` / `COUNT_NO_SHARE` / `COUNT_LEAK` / `COUNT_USE_AFTER_RELEASE` / `COUNT_SLOT_OVERWRITTEN` /
`COUNT_SLOT_DANGLING` / `COUNT_DIRECT_WRITE` / `COUNT_DIRECT_FREE` / `COUNT_RETAIN_MISMATCH` /
`COUNT_RELEASE_MISMATCH` / `COUNT_UNPROVEN`（`@refcounted` と宣言された型の共有）、
`UNIQUE_ALIASED` / `UNIQUE_UNPROVEN` / `UNIQUE_ESCAPES`（他の引数から届く、または本体が保持する
`@unique` 引数）、
`FREE_NONHEAP`（スタックなどヒープ以外の記憶域を指すポインタの `free`）、`BORROW_MOVED` /
`UNCONTRACTED_MOVE`（借用からの move、または受け取りを宣言しない callee への move）、
`REALLOC_UNVERIFIED` / `REALLOC_SELF_REASSIGN`（結果が使用前に確定しない `realloc`、または唯一の
ハンドルが上書きされる `realloc`）、`MISSING_COPY_CONTROL` / `SELF_ASSIGN_UNSAFE` / `DELETE_NONVIRTUAL_BASE` / `RAII_CONSTRUCTOR_ELSEWHERE`（C++）、
`UNSUPPORTED_CONSTRUCT`（koichiro がモデル化しない構文内の確保や解放。捨てずに拒否する）、
加えて `UNKNOWN_RESOURCE` / `STALE_UNSAFE` の衛生チェック。opt-in の軸の下では:
`UNVALIDATED_INDEX`、`UNVALIDATED_SIZE`、`INAPPROPRIATE_BOUND`、`INDEX_MAYBE_NEGATIVE`、
`UNGUARDED_INVARIANT_WRITE`、`INVARIANT_NOT_MAINTAINED`（`@spatial`）、`USE_OF_UNINITIALIZED`
（`@initcheck`）、`REF_INVALIDATED`、`REF_UNPROVEN`、`REF_RETURN_UNDECLARED`、`REF_RETURN_UNPROVEN`、`REF_NOT_PRESERVED`（`@refcheck`）、`TYPE_CONFUSION`（`@typecheck`）、そして `UNGUARDED_ACCESS`、`GUARDED_ESCAPE`、
`UNDECLARED_SHARED_FIELD`、`SET_ONCE_WRITTEN`、`UNDECLARED_SHARED_DATA`、`CONFINED_SHARED`、`NOT_UNSHARED`、`LENT_TO_THREAD`、`LOCK_SECTION_MISMATCH`、`LOCK_NOT_FOLLOWED`、
`LOCK_LEAKED`、`DOUBLE_LOCK`、`UNLOCK_WITHOUT_LOCK`、`LOCK_NOT_ACQUIRED`、
`REQUIRED_LOCK_NOT_HELD`、`LOCK_ORDER_VIOLATION`、`SAME_CLASS_NO_ORDER`、
`UNDECLARED_INDIRECT_CALL`、`UNDECLARED_FN_TARGET`、`FN_TARGET_UNPROVEN`、`FN_TARGETS_NOT_KEPT`（`@threadsafe`）。ループ
（`for`/`while`/`do` および宣言された goto ループ）は収束まで **有界不動点** で
解析されるので、イテレーション跨ぎのハザードが捕捉されます。`break`/`continue` と前方
goto クリーンアップ ラダーがモデル化され、リークは関数のすべての exit で検査されます。

Advisory（`advisory` severity、決してゲートしない —— レビュー層向け）: `GUARDED_BY`、
`REQUIRES_LOCK`、`ACQUIRES`、`RELEASES`、`LOCK_ORDER`、`LOCK_ORDER_CONFLICT`、
`LLM_REVIEW`、`ESCAPE_UNCHECKED`（koichiro が追跡しないフィールドへ所有権が格納された ——
境界は黙って捨てられず表面化される）、`POSSIBLE_DOUBLE_FREE` /
`POSSIBLE_USE_AFTER_FREE`（可視の本体が引数を解放する、コントラクトのない callee ——
`@frees` が宣言されて確定するまでのヒント）、`CONTRACT_UNBOUND`（シグネチャにない引数を
名指しするコントラクト）、`UNKNOWN_VAR`（その時点でハンドルに対する origin を koichiro が
記録していないため、そこでは何も検査されない —— koichiro 自身の記録に対するトリップワイヤであり、
コードについての主張ではない）。

## 実証: Rust では `unsafe` → koichiro では `@unsafe` なしで検証済み

双方向参照（`prev` *かつ* `next`）を持つ双方向連結リストは、安全な Rust では `unsafe`
な生ポインタを必要とします（または *実行時* にチェックされる `Rc<RefCell<…>>`/`Weak`）:
借用チェッカーはリンクの共有された循環所有権を表現できません —— std の `LinkedList`
自体が `unsafe` で構築されています。

同じ構造は koichiro の `@arena` 規律（[`demo/dll.c`](demo/dll.c)）の下で
**`@unsafe` なしでメモリ安全と検証されます**:

```
$ koichiro demo/dll.c
demo/dll.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

すべてのノードは arena に存在し、循環する `prev`/`next` ポインタは arena の寿命を
共有し、個別に解放されるノードはなく、領域が破棄された後に使われるものもありません ——
すべて静的に、すべてのパスで検査されます。安全な Rust が循環参照を *表現する* ために
`unsafe` を強いるところで、koichiro は宣言された検査済みの規律の下でそれらを *検証します*。

**正直なスコープ。** これは *宣言された* `@arena` 規律の下でのメモリ安全性
（use-after-free / double-free / leak / use-after-region-free / 個別解放なし）であり、
Rust の完全な保証 **ではありません**: aliasing-XOR-mutation（`&mut`）やデータレースからの
自由は強制せず、arena は単純さと引き換えにメモリ（領域全体が一度に解放される）を払います。
主張は狭く、そして本物です: koichiro は、単一モデルの言語が `unsafe` に落ちざるを得ない
このパターンを静的に検査可能にする *規律をホストできます*（領域所有権）。対比として
[`demo/vec.c`](demo/vec.c)（`Vec<i32>` 相当）: 構造体フィールドに格納された手動 `malloc`
はクリーンに検証されますが `ESCAPE_UNCHECKED` の **advisory** を上げます —— フィールドの
所有権は黙って通されるのではなく、正直に未検査として示されます。

## 片側で確保し、もう片側で解放する

オブジェクトの解放の方法は、確保の方法と合っていなければなりません。確保と解放が別のファイル、
別の言語で行われる場合も同じです。ファミリーは、その資源を作る関数と、受け付ける解放を名前で
挙げます。それらの関数が同じ実行の中のファイルで定義されていれば、koichiro はその関数が実際に
何を返すか、解放する関数が実際に何を呼ぶかを知っているので、宣言をそれと照らし合わせます。

```cpp
// lib.c は malloc で確保する:   /* @owns */ int *make_node(void) { … malloc … }
// @allocator node { alloc: make_node, free: delete }
```

```
user.cpp:7: error: 'node' is declared released with 'delete', but 'make_node' (lib.c:7) returns memory that is released with 'free' — releasing it any other way is undefined behaviour [DEALLOCATOR_MISMATCH]
```

逆向き（C++ のファイルが `new` で作ったオブジェクトを、別の場所で `free` で解放すると宣言する）も、
1 つのファイルの中（`alloc: malloc, free: delete`）も同じです。ラッパーを経由する解放は最後まで
たどります（`retire_node` が `drop_node` を呼び、それが `free` を呼ぶ）。検査対象のどのファイルも
定義していない解放は照らし合わせられないので、それについては何も報告しません。

## 1 つのアロケータ、複数の型付きデストラクタ

実際のプロジェクトは汎用ラッパーで確保し、その周りの型付きデストラクタを通じて解放します。
そのため `free:` / `free_returns_null:` は複数の解放名を受け付け —— すべてがそのファミリーの
正当な解放であり、それ以外は引き続き `WRONG_DEALLOCATOR` です —— `frees_fields:` は、そのような
デストラクタがオブジェクトの所有フィールドも解放することを記録します:

```c
// @allocator magick::mem { alloc: AcquireQuantumMemory AcquireKernelInfo …,
//                          free_returns_null: RelinquishMagickMemory DestroyKernelInfo …,
//                          frees_fields: DestroyKernelInfo … }
```

フィールドがまだ所有している状態でコンテナを解放するのは、デフォルトでは `LEAK` です —— 素の
`free(s)` に対しては正しく、グラフを解放するために存在するデストラクタに対しては誤りです。そのため
それを許可するのは宣言であり、宣言されていない解放は RED のままです。

ImageMagick でこれらの対を宣言すると件数は増えます（95 ファイル全体で 689 → 729）。これは
リグレッションではなく閉包が外側へ広がった結果です: `DestroyKernelInfo(kernel)` の呼び出しは以前は
コントラクトのない境界でした —— koichiro はそこで解放が起きたことを見られず、そこを通るものは何も
検査されませんでした —— それが今は koichiro が検査する解放になり、今度はそのオブジェクトを誰が
所有しているのかを問うようになります。実際のリークも 1 件見つかりました: `OrderedDitherImage`
（threshold.c）は `SetImageStorageClass` の失敗時に、他のすべての exit が行っている
`DestroyThresholdMap` を行わずに return します。

*2026年9月に、ImageMagick 7.1.2-27 と当時の koichiro で測定した値です。その後の koichiro では件数が異なります。*

## 編集できないコードにコントラクトを付ける

ここまでのコントラクトはすべて宣言の上に置く必要があります —— しかしサードパーティのプロジェクトには
それを置く場所がありません。`@contract` は代わりに関数を名指しするので、語彙全体を、強制インクルード
されるコメントだけのオーバーレイヘッダから使えます:

```c
// @contract qsort            { borrows: $1 }
// @contract DestroyKernelInfo { frees: $1 }
// @contract AddValueToSplayTree { borrows: $1, moves: $2 $3 }
```

引数は名前に加えて位置（`$1`、1 始まり）でも指定でき、たいていはこれが必要になります: C のヘッダは
引数を無名で宣言することが多く、コントラクトを必要とする呼び出し箇所にはプロトタイプしか見えないからです。

これは同じコントラクトが同じ束縛を通じて解決されたものです —— したがって **信頼されるのではなく
検査されます**。本体が翻訳単位内にある関数への `frees:` 宣言はその本体と照合され（解放しなければ
`CONTRACT_NOT_HONORED`）、宣言された `borrows:` 引数を解放すると `BORROW_FREED` です。また借用を
宣言すると呼び出し側に解放の義務が残るので、渡されたまま解放されないポインタは、判定不能な境界ではなく
目に見える `LEAK` になります。シグネチャにない引数を名指しするコントラクトは何も束縛しません ——
境界は安全側である RED のままで、理由を示す `CONTRACT_UNBOUND` の advisory が出ます。

ImageMagick の MagickCore（95 ファイル、プロジェクト本来のコンパイル行）では、
[`demo/imagemagick/koichiro_magick_api.h`](demo/imagemagick/koichiro_magick_api.h) の 10 個の `borrows`
宣言で findings が 657 から 626 に、`UNCONTRACTED_ESCAPE` が 249 から 216 に減り —— 新たに 2 件の
`LEAK` が表面化します。これは仕組みが働いている証拠です: 宣言された境界は判定可能な境界です。
*ファクトリ* には `@allocator` を推奨します —— ファミリーの `alloc:` リストに名前を加えると、リソースと
その deallocator も名指しされるので、リークと `WRONG_DEALLOCATOR` も検査されます（それだけで
xml-tree.c のコントラクトのない解放 26 件のうち 16 件が解消しました）。

*2026年9月に、ImageMagick 7.1.2-27 と当時の koichiro で測定した値です。その後の koichiro では件数が異なります。*

## 侵入型リスト: リンクを宣言し、ドレインを宣言する

もう 1 つの C のリスト —— ノードがヒープ上にあり、フィールドで連鎖し、1 つずつ解放される —— は
arena ではなく、koichiro の確保箇所単位のリソースモデルが表に出るところです。すべてのノードは 1 つの
`malloc` から来るので、プログラムにはオブジェクトの連鎖があるのに koichiro には 1 つのリソースしか
見えていませんでした: 走査中の解放は「その」リソースの解放と読まれ、次のステップは解放後の使用と
読まれていました。

2 つの宣言で連鎖が検査可能になり、どちらも信頼に委ねられることはありません:

```c
/* @mem t::n { free: free, owner: cur, link: next } */   /* per resource… */
// @list Cluster { link: next }                           /* …or per record TYPE */

/* @drains(head) */
for (cur = head; cur != NULL; cur = nxt) { nxt = cur->next; free(cur); }
```

`link:` は、そのリソースがそのフィールドで連鎖したコレクションの NODE であることを示すので、走査は
koichiro が位置づけられないポインタではなく別の要素となり、走査中の解放は ELEMENT を取り除くことになります。
`@drains(head)` は 1 つのループがすべての要素を解放することを示します —— そして koichiro はそれを検査します:
何も解放しないループは `CONTRACT_NOT_HONORED`、何もドレインしないコレクションは `LEAK`、
`free(cur); cur = cur->next;` は `USE_AFTER_FREE`、進める前にカーソルを 2 回解放すると
`DOUBLE_FREE` で、コレクションがドレインされた後はすべてのカーソルがダングリングになります。

[`demo/list.c`](demo/list.c) はこれを 30 行にまとめたもの —— 構築、走査、ドレイン —— で、
クリーンに検証されます:

```
$ koichiro demo/list.c
demo/list.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

TYPE 形式は koichiro が編集できないコードにも届きます。ImageMagick のクラスタリストは
`MagickCore/segment.c` の 9 つの関数で走査されます。強制インクルードされるオーバーレイ
（[`demo/imagemagick/koichiro_magick_lists.h`](demo/imagemagick/koichiro_magick_lists.h)）のコメントだけの
1 行で、このファイルの findings は 83 から 14 になり、54 件の `USE_AFTER_FREE` と 4 件の
`DOUBLE_FREE` はすべて消えます。ヘッダに書けないのは、どのループがリストをドレインするかです ——
それは文についての事実だからです —— そのため、それらのコレクションはループでドレインが宣言されるまで
RED のままです。それこそ koichiro が問うべき問いであり、ファイルの外から答えられる問いではありません。

*2026年9月に、ImageMagick 7.1.2-27 と当時の koichiro で測定した値です。その後の koichiro では件数が異なります。*

## 設定による低レベル検証（`--safety`）

低レベルコードの性質の中には、そもそもソースに現れないものがあります: どの関数が割り込みで走るか、
デバイス API に何が許されるか、ビルドがどれだけのスタックを使うか、DMA エンジンがどのメモリに
届くか。`--safety=project.json` はそれらをプロジェクトファイルと契約ファイルから受け取り、
ソースをそれらと照合して検査します:

```sh
koichiro --format=json --safety=demo/safety/project.json
```

プロファイルで禁止できるのは、ヒープ確保・ブロッキング・待機・再帰と、プログラムの外に届く操作
（`network` 通信、`process` 別プログラムの起動、`file_write` ファイルの変更、`output` 出力）です。C ライブラリの
主な関数は把握しています。`fopen(path, "r")` は何も書き込まず、`fopen(path, mode)` は確定できないので
合格になりません。

| 性質 | ドキュメント |
|---|---|
| 呼び出し閉包内の禁止された効果（割り当て、ブロッキング、待機、再帰）、ブロック単位または関数単位 | [効果](docs/configured_effects.md)、[再帰](docs/configured_recursion.md)、[状態ごとの効果](docs/configured_state_effects.md) |
| リソースの状態機械（操作順序、終了状態、戻り値ごとの結果） | [プロトコル](docs/configured_protocols.md)、[結果](docs/configured_protocol_results.md)、[ブロック](docs/configured_protocol_blocks.md)、[関数境界](docs/configured_function_boundaries.md) |
| 非同期操作に借用されたバッファ（完了前の変更・解放・再利用の禁止） | [非同期借用](docs/configured_async_borrows.md)、[容量](docs/configured_borrow_capacity.md)、[整列](docs/configured_borrow_alignment.md)、[バッファマーク](docs/configured_buffer_marks.md)、[読み出し専用記憶域](docs/configured_storage_permissions.md) |
| 実行文脈（割り込み、スレッド）とそれぞれが許す API | [文脈](docs/configured_contexts.md) |
| 読み出し・書き込み・API アクセスの範囲と整列 | [ソースのアクセス](docs/configured_source_access.md)、[API の容量](docs/configured_access_capacity.md)、[API の整列](docs/configured_access_alignment.md)、[返されるポインタ](docs/configured_return_pointer.md)、[ポインタの再代入](docs/configured_pointer_bindings.md) |
| 順序検査におけるループとカウンタ | [for](docs/configured_for_loops.md)、[do-while](docs/configured_do_while.md)、[符号なし更新](docs/configured_unsigned_updates.md)、[整数引数](docs/configured_integer_parameters.md) |
| 確保契約、プールとヒープの上限、メモリ領域 | [確保](docs/configured_allocation.md)、[メモリ領域](docs/configured_memory_regions.md) |
| 呼び出し深さとスタック使用量（コンパイラの `-fstack-usage` 出力から） | [呼び出し深さ](docs/configured_call_depth.md)、[スタック使用量](docs/configured_stack_usage.md) |
| MMIO レジスタマップ（読み出し専用 / 書き込み専用、write-1-to-clear、読み出しクリア、予約ビット、アクセス幅、必要なバリア） | [MMIO](docs/configured_mmio.md) |
| 外部の WCET ツールが与える実行時間の上限（ビルドに結び付けたもの） | [実行時間](docs/configured_execution_time.md) |
| 契約ファイルを、それが書かれた対象のソース・コンパイルオプション・ターゲットに結び付ける | [適用先ファイル](docs/configured_contract_artifacts.md)、[コンパイル条件](docs/configured_contract_compilation.md)、[ターゲット](docs/configured_contract_target.md) |

すべての義務は `verified`、`conditional`（外部契約の下で成り立つもので、結果はそれらを前提として
列挙します）、`unverified`、`violation` のいずれかとして報告されます。koichiro が解決できないものは
すべて `unverified` で、実行が合格するのは、すべての義務が `verified` であるか、プロジェクトファイルが
明示的に受け入れた前提の下で `conditional` である場合だけです。上記の各ドキュメントには、それぞれが
対象外とする範囲が記載されています。
[`demo/safety/`](demo/safety/) と [`demo/dma/`](demo/dma/) は架空のデバイスを題材にした実例です。
[`demo/littlefs/`](demo/littlefs/README.md) は、littlefs に対する効果検証をコンパイラの呼び出しグラフと
突き合わせた測定です（2,774 件の判定で誤り 0 件）。
[`demo/freertos/`](demo/freertos/README.md) は、実行文脈の検査を FreeRTOS カーネルで同じ方法で測定した
ものです（公開関数のうち割り込みから実行してよいものの判定。5,412 件の判定で誤り 0 件）。
[`contracts/c-library.contracts.json`](contracts/c-library.contracts.json) は、C の文字列関数と
コンパイラ組み込み関数のための契約パッケージで、プロジェクトが選んで取り込みます。

## GREEN が約束すること・しないこと

GREEN が意味するのは、実行された検査の範囲内で、koichiro が解析したコードについて、すべてのパスが
宣言されたコントラクトに適合しているということです。次のことは意味しません:

- **有効にした軸を超えた安全性。** `@spatial` のないファイルでは境界は何も検査されていません。
  `@koichiro` がファイルの一部を示している場合、残りの部分は何も検査されていません。
- **コントラクトを超えた安全性。** koichiro が見ていないコードへのコントラクトは信頼されたもので、
  trusted frontier として列挙されます。`@unsafe` は作者の言明であり、これも列挙されます。
  `verified` は、何も信頼に委ねていない答えです。
- **ビルドが定義するものを超えた安全性。** プリプロセッサで除外されたコード、別の
  `compile_commands.json`、別のターゲットは解析されていません。

koichiro はモデル化できないものをスキップせずに拒否します: `UNSTRUCTURED_GOTO`（後方 goto、ネストした
ラベルへのジャンプ、計算 goto）、`LOOP_FIXPOINT_LIMIT`、`UNSUPPORTED_CONSTRUCT`、そして `--safety`
の下での `unverified`。大規模な実コードでは、これらの拒否も結果の一部です —— それを含む関数は、
再構成されるか宣言されるまで RED のままです。

GREEN であるべきでない GREEN を見つけたら、最小の再現例を添えて報告してください: それは koichiro が
抱えうる最も深刻な種類のバグです。

## アーキテクチャ

解析エンジンはフロントエンドから分離しています。エンジンはフロントエンドに依存しない IR の上で動くので、
C/C++ のパースは差し替え可能な部品です。

```
*.c / *.cpp  ──▶ libclang front-end  ┐
                 (src/frontend_c.nim) ├─▶ Program IR ─▶ typestate engine ─▶ diagnostics
*.mc         ──▶ mini-format parser  ┘   (src/ir.nim)   (src/analyze.nim)
                 (src/parse.nim)
```

| ファイル | 役割 |
|---|---|
| `src/ir.nim` | フロントエンド非依存の IR（`Program`: リソース + 文の木） |
| `src/analyze.nim` | typestate エンジン（origin、may-set 合流、ループ不動点、リーク走査、カバレッジ） |
| `src/clang.nim` | 最小 libclang FFI（by-value 構造体は C ABI に一致） |
| `src/frontend_c.nim`、`src/cfront_*.nim` | 実際の C/C++ と注釈コメントを `Program` へ lowering |
| `src/annotations/` | 注釈語彙のレジストリ |
| `src/compile_db.nim` | `compile_commands.json` からパースフラグを抽出 |
| `src/safety_config.nim`、`src/safety_check.nim` | `--safety`: プロジェクトファイルと契約ファイル、設定による検査 |
| `src/effect_facts.nim`、`src/protocol_*.nim` | `--safety`: 呼び出し閉包の効果、状態機械、借用 |
| `src/parse.nim` | mini-format パーサ（エンジン用フィクスチャ） |
| `src/koichiro.nim` | CLI: 拡張子で振り分け、診断を出力 |

## ほかの言語: IR 交換形式（実験的）

エンジンはソースコードを読みません。フロントエンドが各関数を koichiro の中間表現（IR）に
下ろし、エンジンはそれを解析します。C/C++ のフロントエンドは組み込みです。ほかの言語の
フロントエンドは koichiro の外に置くことができ、関数を JSON ファイルとして渡します。
koichiro はそれを C のファイルと同じように解析します。

```sh
koichiro build/parser.koir.json
```

この形式は実験的（`schemaVersion` 0）で、エンジンの検査が読む情報をすべて記述できます。所有権と
制御の流れに加え、範囲・ロック・初期化・タグ付き共用体・参照の検査に必要な事実も書けます
（どの検査の情報を含むかは記述の中で示します）。各関数が行う呼び出しも記述できるので、記述した単位を `--safety` の
プロジェクトの `sources` に並べ、呼び出し先の C のコードと合わせて検査できます。koichiro は完全には理解できない記述を拒否し、フロントエンドは
翻訳できなかった構文を `unsupported` という操作として書きます（これは報告されます）。
詳しくは [docs/ir_interchange.md](docs/ir_interchange.md)（英語）を参照してください。

## テスト

`tests/*.mc` はエンジンを直接駆動し（17 ケース）、`tests/ir/*.koir.json` は IR 交換形式を
通して駆動します（104 ケース）。`tests/c/*.c` と `tests/cpp/*.cpp` は、
それらのシナリオに加えて注釈固有のチェックを実際の C / C++ で書いたものです（440 ケース）。ランナーは
各ファイルを libclang で lowering し、生成された診断を —— **その発生行も含めて** —— 各ファイルの
`//EXPECT CODE` マーカー（その行自体に書くか、`//EXPECT CODE@LINE`）と突き合わせて検証します。
行が違っても、診断の過不足があっても suite は失敗します。`tests/run_tests_project.nim` は
プロジェクト横断のカバレッジ結果を、`tests/run_tests_*.py` の各 suite は `--safety` をエンドツーエンドで、
`demo/verify_three_state.py` は [三段階コーパス](demo/README_three_state.md) とそこから生成される
MCP サーバの資料を検査します。

## ライセンス

koichiro は Apache License 2.0 で提供しています（[LICENSE.md](LICENSE.md)）。他のプロジェクトに由来する素材と
そのライセンスは [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) に記録しています。
