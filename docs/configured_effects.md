# 設定による操作制約の検証

`koichiro --safety=project.json` は、指定した C 関数・ブロックとその呼び出し先に対し、
設定された操作制約を必須検証する。この操作制約の能力 ID は `source-effects.c.v1`。
[状態遷移検証](configured_protocols.md)をプロファイルに追加することもできる。
所有ポインタを引数に渡さない関数呼び出し、条件式や return 式の呼び出しも追跡する。

```sh
koichiro --format=json --safety=demo/safety/project.json
```

付属例は、純粋な関数を `verified`、ヘルパー経由で待機APIを呼ぶ関数を `violation` と報告し、
終了コード 1 を返す。[ソース](../demo/safety/driver.c)、[設定](../demo/safety/project.json)、
[外付け契約](../demo/safety/board.contracts.json)を参照。

## 検証する性質

| 効果 | 意味 |
| --- | --- |
| `heap_allocate` | ヒープ割り当てを行い得る |
| `recurse` | ソースの呼び出しグラフに循環がある、または外部契約が再帰を宣言する |
| `block` | ブロッキングを行い得る |
| `wait` | 待機を行い得る |
| `network` | 通信を行い得る（`socket`、`connect`、`send`、`getaddrinfo` など） |
| `process` | 別のプログラムを起動し得る（`system`、`popen`、`fork`、`exec` 系、`posix_spawn` など） |
| `file_write` | ファイルを作成・変更・削除し得る（書き込みモードの `fopen` / `open`、`unlink`、`rename` など） |
| `output` | 標準出力・標準エラー・システムログへ出力し得る（`printf`、`puts`、`syslog` など） |

設定した禁止集合と、呼び出し閉包の可能な効果集合の交わりが空であることを検査する。
分岐・ループ中の呼び出しも集合に含める。再帰は呼び出し経路上の循環を検出し、
[recurse 効果](configured_recursion.md)として報告・禁止できる。
これは保守的な効果解析で、経路の実行可能性やループの終了性は証明しない。
`FORBIDDEN_EFFECT` は静的な可能効果の上限が要求に反することを示し、実際にその経路を実行したという意味ではない。

標準 C の `malloc`, `calloc`, `realloc`, `aligned_alloc`, `posix_memalign`, `strdup`, `strndup` は
外部関数である場合、版付きモデルの割り当て操作として認識する。
同じ関数の実装を解析している場合はその本体をたどる。
独自APIは本体または外付けの効果契約が必要。解放関数も「割り当てない」と暗黙には決め付けない。
既知のアロケータも、割り当てるという事実だけでは「ブロックしない・待機しない」とは証明できない。
その効果は外付け契約がなければ未検証として残す。

この能力の `verified` は**指定されたソース上の操作制約についての結果**である。
所有権・寿命・排他借用・MMIO・DMA・スタック・WCETや、コンパイラが機械語に挿入する処理を
含む低レベル安全性全体の保証は、まだこのコマンドに統合されていない。
既存の所有権・空間・ロック等の検査は従来の CLI で実行する。

### 外部への効果（`network`、`process`、`file_write`、`output`）

C ライブラリの主な関数については、koichiro がこの 4 つの効果の有無を知っている。呼び出しの引数で決まる
ものは、定数の引数から判定する。

```c
fopen(path, "r");                 /* ファイルを変更しない */
fopen(path, "w");                 /* file_write */
fopen(path, mode);                /* mode が定数でない: UNSETTLED_EFFECT（未検証） */
fprintf(stderr, "...");           /* output */
write(fd, buf, n);                /* fd の先が分からない: UNSETTLED_EFFECT */
```

- 起動した別のプログラムが何をするかは分からない。`system` は `process` であり、残りの 3 つは未検証になる。
- 禁止していない効果について決まらないことがあっても、結果には影響しない。
- 知らない関数は「何もしない」とはみなさない。本体も契約もなければ `MISSING_EFFECT_CONTRACT`。
- 契約で、既知の効果をなかったことにはできない。決まらない呼び出し（上の `write` など）は契約で確定できる。

契約ファイルがこの 4 つについて述べるには `"effectVocabulary": 2` を書く。書いたファイルでは、各関数の
`effects` が 4 つについても完全な一覧になる。書いていないファイルは 4 つについて何も述べていないものと扱い、
禁止した profile からその関数に届けば `UNSTATED_EFFECT`（未検証）になる。状態遷移の `forbidWhile` には
この 4 つは指定できない。

## Project ファイル

```json
{
  "schemaVersion": 1,
  "kind": "project",
  "id": "my_driver",
  "sources": ["driver.c", "helper.c"],
  "clangArgs": ["-I", "include", "-DDEVICE_REV=2"],
  "contracts": ["board.contracts.json"],
  "profiles": {
    "irq": {"forbid": ["heap_allocate", "block", "wait"]},
    "no_heap": {"forbid": ["heap_allocate"]}
  },
  "checks": [
    {"file": "driver.c", "function": "irq_entry", "profile": "irq"}
  ],
  "acceptedAssumptions": ["board.wait.contract"]
}
```

`schemaVersion`, `kind`, `id` は各仕様ファイルに必須。
合成後の `sources` は空にできず、少なくとも一つの `checks` または `@verify` が必要。
`profiles` の各 profile は空でない `forbid` または `protocols` を持つ。
その他の省略可能フィールドは空として扱う。

ファイル参照は宣言元 JSON のディレクトリ基準。
`clangArgs` の相対パスもそのフィールドを宣言した JSON のディレクトリ基準である。
解析に使った有効引数を結果に出力する。安全性に関わるコンパイル条件を黙って落とさないため、
このモードは compile database を暗黙に探索しない。必要な条件を `clangArgs` に指定する。
compiler response file は未対応として拒否する。Clang の警告・エラーは入力エラーとして拒否する。

`--safety` と従来のファイル指定、`--project`、`--compile-commands`、`--emit-contracts`、
`--dump-ir`、追加 Clang 引数の同時指定はエラー。同じオプションの重複や空パスも拒否する。

`checks` は定義ファイルと関数名が一致する定義を一意に選ぶ。`symbol` を追加指定すると
Clang USR でも一致を要求する。ゼロ件・複数件の一致はエラー。
内部リンケージのシンボルは定義ファイルを含む ID とし、別ファイルの同名 `static` 関数を混同しない。
一致した ID は結果の `symbol` と診断の `callChain` に出力する。

## 関数・ブロックの必須検証

```c
// @verify(irq)
int irq_entry(void) {
  return helper();
}

void routine(void) {
  initialize();
  // @verify(no_heap)
  {
    process();
  }
}
```

`@verify(profile)` は直後の関数定義または `{ ... }` ブロックに適用する。
空白とコメントを挟める。任意の文へ自動的に範囲を広げず、結び付けられない注釈はエラー。
未知 profile、不正構文、設定なしの通常解析もエラーにする。注釈が黙って無視されて成功しない。

ブロック内の呼び出し先は関数全体をたどる。ブロック外の直接操作はそのブロックの禁止集合には含めない。
この軸に持続する状態は効果集合であり、所有状態や非同期借用のブロック入出力契約は今後の実装対象。
`@unsafe` はこの検査を抑制しない。
外側で宣言した cleanup 属性付きローカルも、ブロック内の return で終了処理を呼び得る。
このため、囲む関数にある未対応構文の不確実性はブロックにも保守的に引き継ぐ。

## 外付け効果契約

```json
{
  "schemaVersion": 1,
  "kind": "contracts",
  "id": "example.board",
  "version": "1",
  "functions": [
    {
      "symbol": "c:@F@board_wait",
      "effects": ["block", "wait"],
      "assumption": "board.wait.contract"
    }
  ]
}
```

`functions` の各要素には `symbol`, `effects`, `assumption` を必須とする。
`effects: []` はrecurse を含む対応効果を一つも生じないという契約で、外部実装なら明示された前提である。
`preservesProtocols` は状態遷移検証用の省略可能な真偽値（[意味と制約](configured_protocols.md)）。
`accesses` は[持続借用検証](configured_async_borrows.md)用の外部メモリアクセス契約。
操作制約だけを選択した結果は、この追加契約の適合性まで検証済みであるとは意味しない。
`version` は宣言版を記録するもので、ライブラリ実体との版一致の証明ではない。

外部契約は USR で呼び出しに結び付ける。名前だけで overload 全体に適用しない。
どの定義・呼び出しにも一致しない契約、同じシンボルへの複数契約は入力エラー。
既知の割り当て操作を `effects: []` で純粋な操作へ変更できない。
実装を解析できる場合は宣言で置き換えず、本体の効果が契約の集合に収まることを確認する。
未解決の呼び出し等が本体に残れば契約適合性も未検証となる。

宣言は検証結果ではない。契約に `verified` 等の未知フィールドを追加すると入力エラーになる。
`acceptedAssumptions` は許容する前提の明示的なリストで、許容しても `conditional` は `verified` にならない。

## 継承・厳密な入力検査

Project の `extends: ["base.json"]` で共通設定を再利用できる。

- 同じ profile の禁止集合は和集合で合成し、継承先から禁止を取り除けない。
- sources、checks、契約参照、許容前提は重複を除いて合成する。
- 異なる有効 `clangArgs` は競合として拒否する。仕様 ID の衝突、契約シンボルの衝突も拒否する。
- 循環参照、存在しないファイル、未知キー・効果・profile・前提、型不一致を拒否する。
- JSON の重複キーはオブジェクト化の前に拒否し、エスケープ表記の同じキーも検出する。
  コメント、末尾コンマ、余分な文書、不正 UTF-8 は受理しない。

schema version 1 の kind は `project` と `contracts`。
`target` / `device` や状態機械等を、現時点の parser が読み飛ばすことはない。未対応形式はエラーになる。

## 関数ポインタ経由の呼び出し

関数ポインタ型の引数を通じた呼び出しは、たどっている呼び出し経路上でその引数に渡された関数へ進む。

```c
static int each(int (*cb)(void *), void *d) { return cb ? cb(d) : 0; }
int entry(void) { return each(leaf, NULL); }   /* each の中の cb(d) は leaf として検査する */
```

- 関数名で渡された関数をたどる。引数をそのまま別の関数へ渡した場合も、渡した先でたどる。
- 関数本体が引数へ代入した関数（`cb = other;`）も、渡された関数に加えてたどる。
- null ポインタ定数を渡した呼び出しには、呼び出す先がない。
- 呼び出し経路ごとに区別する。同じ関数でも、別の関数を渡した呼び出し元は別々に検査する。

次のものは、たどる先がソースから決まらない。該当するポインタの記号に効果契約が必要で、なければ
`UNRESOLVED_EFFECT_CALL`（未検証）になる。診断は契約を書くべき記号を示す。

| ポインタ | 契約の記号 |
| --- | --- |
| 構造体のフィールド（`cfg->read(...)`） | フィールドの USR（`c:@S@lfs_config@FI@read`） |
| 検査の起点、または外部リンケージの関数の引数 | 関数の記号 + `@param:` + 引数名（`c:@F@walk@param:visit`） |
| メモリから読み戻した値・関数以外の式を代入された引数 | その引数の記号（同上の形式） |
| 変数に入れた関数ポインタ | 変数の USR |

ポインタへの契約は「そこに設定され得るすべての関数が、この効果の範囲に収まる」という宣言である。
宣言はそのまま信じず、ソースで確かめられる範囲は検証する。

- 解析対象のソースが、そのフィールド・変数に関数を設定している箇所（代入、指示付き初期化子、
  位置による初期化子）ごとに、設定された関数の効果を契約と突き合わせる。契約にない効果を
  持ち得る関数が設定されていれば `CONTRACT_EFFECT_MISMATCH`（違反）で、設定している行を示す。
- 設定された関数の効果が確定できない場合は `CONTRACT_BODY_UNVERIFIED`、関数名でない値
  （別の関数の戻り値など）が設定されている場合は `CONTRACT_STORE_UNKNOWN`。どちらも未検証。
- 解析対象のソースの外で設定されるものだけが前提として残る。これは外部関数への契約と同じ
  境界で、結果に前提として列挙される。

引数への契約は、不明な部分だけを補う。その引数に渡されたとソースから分かる関数は、契約があっても
本体をたどる（契約で違反を隠すことはできない）。

関数が自分のローカル変数（構造体やその配列）にコールバックを保存し、後で読み戻して呼ぶ場合
（`stack[sp] = (struct frame){ .cb = cb }; ... cb = stack[sp-1].cb;`）は、契約なしで解決する。
そのローカルを書けるのはその関数だけなので、保存した値がソースから決まる。ローカルのアドレスを
他へ渡している、まるごと別の値を代入している、といった場合は決まらないので、未検証になる。

## 同梱の C ライブラリ契約

[`contracts/c-library.contracts.json`](../contracts/c-library.contracts.json) は、標準 C の文字列・メモリ関数
（`memcpy`, `memset`, `strlen`, `strchr` など）とコンパイラ組み込み関数（`__builtin_bswap32`,
`__builtin_clz` など）を「対応する効果を一つも生じない」と宣言する契約パッケージ。
project の `contracts` に追加し、前提 `c-library.string.no-effects` と `compiler.builtins.no-effects` を
`acceptedAssumptions` に書いて使う。自動では適用しない。

```json
"contracts": ["path/to/contracts/c-library.contracts.json", "board.contracts.json"],
"acceptedAssumptions": ["c-library.string.no-effects", "compiler.builtins.no-effects"]
```

契約ファイルの最上位に `"library": true` があるパッケージは汎用パッケージとして扱い、project が
使っていない項目があってもエラーにしない。これがない契約ファイルでは、どの宣言・呼び出しにも
一致しない記号は従来どおり入力エラーである。`free`, `printf`, `abort` などは実装によって効果が
異なり得るため含めていない。必要なら project 側の契約で宣言する。

実コードでの測定は [`demo/littlefs/`](../demo/littlefs/README.md) を参照。

## 結果・終了コード・追跡情報

| status | 意味 |
| --- | --- |
| `verified` | 指定された効果の義務が成立し、外部契約への依存なし |
| `conditional` | 明示された外部契約の下で義務が成立 |
| `unverified` | 未解決呼び出し、契約欠落、解析未対応など |
| `violation` | 禁止効果または契約との不整合を検出 |

0 = accepted、1 = 違反・未検証・未許容前提、2 = 入力・設定・パースのエラー。
conditional でも全前提が project に明示的に許容されていれば 0 になる。
全体と個々の義務の status を別々に記録する。違反と未検証が同時にあっても各診断を残す。

JSON には対象ソース・関数/ブロック範囲・profile・能力 ID・呼び出し列・前提・契約の出典と宣言版、
Clang 版・Koichiro 版と実行バイナリの fingerprint・有効引数・作業ディレクトリを出力する。
設定、契約、ソースと Clang が読んだヘッダの内容 fingerprint は `inputs` に保持する。
この版は SHA-1 を変更追跡に使用し、署名や外部証明の検証には使用しない。
毎回すべての設定済み翻訳単位を解析し、過去の結果やキャッシュを証明として再利用しない。

## 現在の解析境界

C++ の暗黙の構築・破棄・dispatch、inline assembly、cleanup 等の局所属性、可変長配列型の
sizeof、並列 pragma の runtime 効果は未対応として成功を拒否する。
純粋性を推測してこれらの呼び出しを消さない。C++ の既存所有権検査への対応とは別の能力である。

値が整数定数になる sizeof / _Alignof は、オペランドを評価しない（C11 6.5.3.4p2）ので効果なしとして扱う。
可変長配列型の sizeof だけがオペランドを評価し得るため、未対応のまま拒否する。

次の段階は、所有権等との統合、汎用状態機械と持続借用、target / device の領域・MMIO・DMA 制約。
資源量・実時間の証拠も別途必要であり、この source-phase 結果から時間保証を導かない。

## 検証

```sh
python3 tests/run_all.py
```

実 C/C++ を CLI に渡して、禁止効果の推移、複数翻訳単位、内部シンボル、必須ブロック、
契約適合性、前提と四分類、入力の不正、継承、依存ヘッダ変更を検査する。
既存 C/C++ テストの `t236_configured_effects.c` でも従来の所有権解析を維持することを確認する。
