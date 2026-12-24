# koichiro

[English](README.md) · [简体中文](README.zh.md) · [日本語](README.ja.md) · [Español](README.es.md) · **Português** · [Français](README.fr.md) · [Deutsch](README.de.md)

**O koichiro verifica o código C e C++ em relação às regras de segurança de memória que ele declara.** Você escreve como comentários, ao lado do código, quem é dono de um buffer, quem o libera e quanto tempo dura um empréstimo; o koichiro verifica, estaticamente e em todo caminho, que o código faz o que esses comentários dizem. Não é um compilador e não altera o seu build.

**Feito para escrever C/C++ com agentes de IA.** Por meio do seu [servidor MCP](#com-agentes-de-programação-com-ia-mcp), um agente verifica o C/C++ que acabou de escrever, pergunta por que um achado aparece e como é a correção, e repete até que as verificações não relatem nada. A segurança de memória passa a fazer parte do ciclo de escrita do agente em vez de uma revisão posterior, e as anotações que ele escreve ficam no código como regras que o koichiro continua verificando.

> Status: **v0.5.3**, desenvolvimento inicial. As interfaces, o vocabulário de anotações e a
> saída JSON ainda podem mudar.
>
> Anteriormente chamado **kenbi** (até a versão 0.3.4).

## Um primeiro olhar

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

`@koichiro` coloca o arquivo sob a verificação de posse, e `@mem` declara um tipo de recurso e como ele é alocado e liberado. Troque o retorno antecipado por `{ free(p); return NULL; }` e o arquivo relata `ok — no findings from the checks that ran`, com código de saída 0. A linha `checked:` faz parte de todo resultado: a ausência de achados cobre apenas as verificações que ela lista.

A tabela conta cada função para cada verificação: a verificação foi executada nela, a função não contém nada que a verificação examine, ou contém algo e a verificação não foi executada. `nothing left unchecked` é a proporção de funções que estão nos dois primeiros grupos para todas as verificações. O número mostra até onde as verificações chegaram, não decide o resultado, e uma verificação executada ainda pode ter relatado achados.

## O que o diferencia

- **Declarado, não inferido.** O koichiro não adivinha o que o código significa. Ele verifica o código em relação ao que as anotações declaram, então um achado é um lugar onde o código se afasta de uma regra declarada, não um padrão que parece suspeito.
- **O não provado não é verde.** Onde o koichiro não consegue mostrar que todo caminho segue as regras, ele relata um achado, e o que não consegue modelar (um `goto` para trás, por exemplo) também relata em vez de pular. Um resultado sem achados é a afirmação que o koichiro sustenta.
- **Todo caminho, sem executar o código.** Sanitizers e testes veem os caminhos que executam; o koichiro segue todo caminho por laços, retornos antecipados, escadas de limpeza com `goto` e exceções de C++.
- **Determinístico, com o escopo declarado.** A mesma entrada dá a mesma saída, e cada resultado nomeia as verificações executadas, os contratos em que se apoia e cada `@unsafe` que silenciou um achado.
- **Adoção gradual.** Cada verificação é ativada separadamente, por arquivo, função ou bloco, para que o código existente não vire uma parede vermelha.

## Com agentes de programação com IA (MCP)

O [servidor MCP](mcp/README.md) dá a um agente o verificador e o material para agir a partir dele:

| | o que o agente recebe |
|---|---|
| `check_memory_safety` | os achados do koichiro, com um resumo que informa quais verificações rodaram em quais funções, para que “nenhum achado” nunca seja lido como “seguro” |
| `explain_finding` | para um código de achado ou um identificador CWE: o que o dispara, por que uma correção pela metade ainda falha, e a correção com o contrato que ela declara |
| `check_configured_safety` | para regras que não são segurança de memória (`// @verify(profile)`, `--safety`): se uma função e tudo o que ela chama ficam longe do que seu perfil proíbe — alocação no heap, recursão, bloqueio — e em que cada resultado se apoia |
| `koichiro://annotations` | a referência de anotações |
| `koichiro://patterns` | formas seguras de C/C++ que o koichiro aceita, ao lado das formas inseguras que ele rejeita |

O ciclo é escrever → verificar → explicar → corrigir → verificar de novo, e quem decide quando termina é o koichiro, não o modelo. O servidor também orienta o agente a não repetir em comentários o que uma anotação já diz: a anotação é verificada, um comentário não.

O ciclo em [`demo/quickstart.c`](demo/quickstart.c), com as respostas reais do servidor (cada resumo é seguido do documento JSON completo do koichiro, omitido aqui):

1. O agente escreve `dup_name` e chama `check_memory_safety`:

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

2. Ele chama `explain_finding` com `LEAK` e recebe exemplos trabalhados; o primeiro termina com a correção:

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

3. Ele libera `p` no retorno antecipado (`if (p[0] == '\0') { free(p); return NULL; }`) e verifica de novo:

   ```text
   koichiro: no findings in 1 file(s) from the checks that ran. This is not a statement about anything outside the scope below.

   Scope — the result covers only this:
     - ownership, lifetime and null (`@koichiro`, or a file with no marker): checked in every function
     - NOT checked anywhere: bounds (`@spatial`); locks (`@threadsafe`); initialisation (`@initcheck`); tagged unions (`@typecheck`); references into managed storage (`@refcheck`)
     - all 1 function(s): every check either ran or had nothing to look at
     - verified (nothing taken on trust): 1 of 1 adopted memory-relevant functions
     - code the preprocessor excluded under these flags was not analysed
   ```

[`integrations/agent/`](integrations/agent/) traz instruções equivalentes para Claude Code (`koichiro/SKILL.md`), agentes no estilo Codex (`AGENTS.md`) e GitHub Copilot.

A configuração está em [`mcp/README.md`](mcp/README.md#configure-in-an-mcp-client).

## O que é verificado

Cada verificação é ativada separadamente:

| eixo | ativação | o que é verificado |
|---|---|---|
| propriedade / tempo de vida | `@koichiro` (ou um arquivo sem marcador) | use-after-free, double free, vazamentos em todas as saídas, use-after-move, desalocador errado, retornos pendentes (dangling), tempos de vida de empréstimos e de arenas, contratos declarados confrontados com os corpos das funções, proprietários RAII de C++, ponteiros inteligentes e caminhos de exceção |
| nulo | sempre, com `@nullable` / `@nonnull` | dereferência de um ponteiro possivelmente nulo ou sabidamente nulo, com estreitamento sensível ao fluxo |
| limites | `@spatial` | um índice ou tamanho não confiável que chega a um buffer precisa de uma verificação de limite presente, suficiente e segura contra overflow; `@counted_by` e invariantes de estruturas de dados declarados (`@invariant` / `@maintains`) |
| inicialização | `@initcheck` | um local lido antes de ser atribuído em todos os caminhos |
| uniões etiquetadas | `@typecheck` + `@variant` | um membro de união usado onde sua etiqueta (tag) não está provada |
| referências | `@refcheck` + `@invalidates` / `@preserves` | um ponteiro, uma referência ou um iterador para dentro de um buffer ou contêiner, usado após uma chamada que pode tê-lo realocado ou liberado |
| contagem de referências | `@refcounted` no tipo | cada cota tomada é devolvida exatamente uma vez, nada é usado depois da última, os ponteiros armazenados mantêm a sua, e as funções de retenção / liberação fazem o que a declaração diz |
| locks | `@threadsafe` | acesso sem guarda, locks desbalanceados, ordem de locks declarada (deadlock AB-BA) |
| propriedades de baixo nível | `--safety=project.json` | efeitos proibidos em um fecho de chamadas, máquinas de estados de recursos, profundidade de pilha e de chamadas, regiões de memória, MMIO e mais — veja [Verificação de baixo nível configurada](#verificação-de-baixo-nível-configurada---safety) |

Um marcador escrito acima de uma função cobre essa função; um sem nenhuma função nas poucas linhas
seguintes cobre o arquivo inteiro. Para cobrir o arquivo inteiro onde quer que o marcador esteja
escrito, acrescente `file`: `// @koichiro file`, `// @spatial file`, `// @refcheck file`.

Um front-end libclang rebaixa ("lowering") C / C++ real (lendo `compile_commands.json`) para um
motor de typestate. Os laços são analisados até um ponto fixo limitado; escadas de limpeza com
`goto` para frente, `break` / `continue` e `try` / `catch` são modelados, e tudo o que o koichiro
não consegue modelar é reportado em vez de ignorado. A saída é texto ou `--format=json`.

## Início rápido

Com um binário pré-compilado — Linux (x86-64), macOS (Apple silicon) ou Windows (x86-64), na
[página de versões](https://github.com/puffball1567/koichiro/releases):

```sh
# Debian / Ubuntu; for other systems see "Instalar a libclang por sistema operacional" below.
sudo apt-get install libclang1-14 libclang-common-14-dev
tar xzf koichiro-<version>-linux-x86_64.tar.gz
./koichiro-<version>-linux-x86_64/koichiro --version      # prints the libclang it found
./koichiro-<version>-linux-x86_64/koichiro path/to/file.c
```

O arquivo contém o executável `koichiro`, o pacote de contratos para a biblioteca C e as licenças;
coloque-o onde quiser. A libclang não está incluída — o koichiro usa a do sistema.

O binário para Linux precisa da glibc 2.35 ou posterior (Ubuntu 22.04, Debian 12). Para um sistema
mais antigo, para macOS em Intel e para Linux em arm64 não há binário pré-compilado: compile a
partir do código-fonte. Os binários são testados com a libclang 14 a 20 no Linux, o LLVM 18 do
Homebrew no macOS e o LLVM 20 no Windows; a libclang do Xcode e das suas Command Line Tools está
entre os locais procurados, mas não faz parte desses testes.

A partir do código-fonte:

```sh
# Nim 2.2 or later: https://nim-lang.org/install.html
sudo apt-get install libclang1-14 libclang-common-14-dev
git clone https://github.com/puffball1567/koichiro
cd koichiro
nimble build -d:release
./koichiro demo/quickstart.c
```

## Requisitos

- **libclang** 14 a 20: apenas a biblioteca compartilhada (`.so` / `.dylib` / `.dll`), carregada
  quando o koichiro inicia. Os cabeçalhos `clang-c` não são necessários.
- **os cabeçalhos embutidos do clang** (`stddef.h`, `stdarg.h`, …), de que a libclang precisa para
  analisar qualquer arquivo que inclua um deles. A maioria dos pacotes clang/LLVM os traz com a
  biblioteca; no Debian e no Ubuntu eles são o pacote separado `libclang-common-N-dev`.
- **Nim** >= 2.2 ([instalação](https://nim-lang.org/install.html)), apenas para compilar a partir
  do código-fonte.

### Qual libclang é carregada

O koichiro procura a libclang pelos nomes e nos locais que os pacotes do sistema usam:
`libclang.so` e `libclang-13..20.so` no Linux; o LLVM do Homebrew, as Xcode Command Line Tools e o
Xcode no macOS; o `PATH` e `C:\Program Files\LLVM\bin` no Windows. Para indicar uma você mesmo,
defina `KOICHIRO_LIBCLANG` com o caminho da biblioteca:

```sh
KOICHIRO_LIBCLANG=/usr/lib/llvm-18/lib/libclang.so.1 koichiro file.c
```

`koichiro --version` mostra a libclang carregada; quando nenhuma pode ser carregada, o koichiro lista o
que tentou e para. Os cabeçalhos embutidos vêm do diretório `lib/clang/<version>` ao lado da
biblioteca carregada, a menos que a linha de compilação tenha seu próprio `-resource-dir`.
(`-d:koichiroLibclang=...` na compilação continua definindo o padrão de um build.)

## Compilação e testes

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

### Instalar a libclang por sistema operacional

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

**macOS** (LLVM do Homebrew, ou as Xcode Command Line Tools)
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

## Uso

```
koichiro [--format=text|json|sarif] [--compile-commands=PATH] [--project[=PATH]]
      [--baseline=PATH | --write-baseline=PATH] [--emit-contracts]
      <file> [more...] [-- <extra clang args>]
koichiro [--format=text|json] --safety=project.json
koichiro --version
```

- `koichiro --version` mostra a versão do koichiro e a libclang que ele carregou.
- `*.c *.cc *.cpp *.cxx` → front-end libclang (C ou C++ conforme a extensão).
- `*.mc` → mini-formato.
- Para C/C++, as flags de análise vêm de `compile_commands.json`: passe-o com
  `--compile-commands=PATH`, ou ele é descoberto automaticamente subindo a partir do
  arquivo-fonte. Tudo após `--` é anexado à linha de comando do clang.
- Criar o `compile_commands.json` pode executar código do próprio projeto: a configuração do CMake
  executa o `CMakeLists.txt`, e uma ferramenta que registra uma compilação a executa. Para código
  em que você não confia, crie-o em um ambiente isolado, ou passe os arquivos-fonte diretamente
  com as flags necessárias após `--`. Mesmo assim, um banco de dados encontrado em um diretório
  superior é usado; acrescente `--compile-commands=/dev/null` para não usar nenhum. Veja
  [SECURITY.md](SECURITY.md).
- `--project[=compile_commands.json]` analisa todas as unidades de tradução que o banco de
  dados lista. Os achados de cada arquivo continuam sendo apenas dele (as anotações têm escopo de
  arquivo, e a análise também) — o que isto acrescenta é o **fecho**: uma chamada com contrato a
  uma função definida em outra unidade analisada resolve-se no veredito dessa unidade, de modo
  que um GREEN cujo fecho de dependências inteiro foi analisado e é GREEN conta como *verified*,
  e a fronteira de confiança se estreita ao que nada no projeto define (uma biblioteca
  distribuída como binário, o SO, uma borda de FFI). Sem caminho, o banco de dados é encontrado
  subindo a partir do primeiro arquivo informado.
- `--format=json` emite achados legíveis por máquina com códigos estáveis (para CI, editores e
  agentes); `--format=text` (padrão) é legível por humanos.
- `--format=sarif` escreve os achados como um log SARIF 2.1.0, o formato que o GitHub code scanning
  e outros serviços leem. Cada achado carrega uma impressão digital que não depende da sua linha,
  de modo que um alerta é acompanhado quando o código ao redor se move.
- `--write-baseline=PATH` registra os achados de uma execução (e termina com `0`);
  `--baseline=PATH` passa então a relatar apenas os achados que não estão nesse registro, e só
  eles decidem o código de saída. Os achados registrados continuam sendo achados — a saída os
  conta e diz isso — mas não atrapalham enquanto você adota o koichiro, ou ativa uma nova
  verificação, em código que já tem alguns. A correspondência é por arquivo, código e mensagem,
  não por linha. Em JSON cada achado recebe `baseline: "new" | "known"`; em SARIF,
  `baselineState`.
- `--safety=project.json` executa as verificações de baixo nível configuradas descritas em
  [Verificação de baixo nível configurada](#verificação-de-baixo-nível-configurada---safety).
- Código de saída: `0` limpo · `1` problemas encontrados · `2` erro de uso / análise.

### Em CI

Registre o ponto de partida uma vez e faça o commit; depois, cada execução falha apenas pelo que
é novo:

```yaml
- run: koichiro --format=sarif --baseline=koichiro-baseline.json --project > koichiro.sarif
- uses: github/codeql-action/upload-sarif@v3
  if: always()
  with:
    sarif_file: koichiro.sarif
```

Execute `koichiro --write-baseline=koichiro-baseline.json --project` novamente sempre que achados forem
corrigidos, para que o registro diminua com eles.


## Ativação: arquivo, função ou bloco

`@koichiro` marca o que está sob disciplina — achados fora dela são descartados, de modo que a
adoção é gradual e nunca uma parede de vermelho. O marcador se vincula ao que estiver logo abaixo
dele:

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

Um bloco sob disciplina **não** coloca sua função sob ela: tais blocos são contados e reportados
em uma linha própria (`blocks adopted`), nunca somados à contagem de funções adotadas.

## Distribuindo contratos para uma biblioteca

Uma sobreposição (overlay) de contratos é um arquivo de comentários — pode ser publicada ao lado
de uma biblioteca, ou escrita por um consumidor para uma biblioteca que nunca ouviu falar do
koichiro. Em ambos os casos, quem a recebe precisa saber o que ela descreve, então a overlay o
declara e o koichiro verifica o que puder:

```c
// @contracts_for ImageMagick { version: 7.1.2-27, requires: MAGICKCORE_QUANTUM_DEPTH=16 }
// @allocator magick::mem { alloc: AcquireQuantumMemory, free_returns_null: RelinquishMagickMemory }
// @contract qsort { borrows: $1 }
```

- `requires:` é **verificado** contra a linha de compilação. Um build que contradiz uma condição
  é um erro (`CONTRACT_PACKAGE_MISMATCH`) — esses contratos foram escritos para um build
  diferente, então o que prometem pode não valer. Uma condição que a linha de compilação não
  decide é reportada como *unverified*, nunca como satisfeita.
- `version:` é mantido como **declarado**. O koichiro não consegue ler a versão de uma biblioteca a
  partir do código-fonte e não finge conseguir; o relatório diz "version declared, not verified".

`--format=json` carrega tudo isso (`contractPackages` com `versionDeclared`, `requires`,
`mismatched`, `unverified`, `appliesToThisBuild`), de modo que um consumidor pode decidir se
confia em um conjunto de contratos antes de depender dele.

### Publicando um conjunto de contratos

`--emit-contracts` imprime a *superfície* de contratos do que foi analisado, em vez de
verificá-lo — a forma que uma biblioteca distribui para que outra ferramenta (um verificador
diferente, um gerador de bindings, o front-end de outra linguagem) possa cobrar dos chamadores
os contratos da biblioteca sem reler seus comentários:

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

`resources` é o vocabulário alloc → free: um consumidor a quem só se informam os desalocadores
não consegue saber qual chamada lhe entregou a obrigação em primeiro lugar. E todo contrato
carrega o `status` que esta execução estabeleceu para a implementação por trás dele, porque "um
contrato está declarado" não pode ser lido como "a implementação foi verificada":

| `status` | o que a execução estabeleceu |
|---|---|
| `declared` | nenhuma implementação aqui (um protótipo, ou um contrato escrito de fora) — **nada foi verificado** |
| `unchecked` | o corpo está presente mas não está sob `@koichiro`: o koichiro não o verificou |
| `red` | o corpo está sob `@koichiro` e contradiz seus contratos — não dependa dele |
| `green` | verificado e limpo, apoiado em confiança (um chamado com contrato não coberto, ou um `@unsafe`) |
| `verified` | verificado e limpo, assim como todo o seu fecho com contratos: nenhum resíduo |

Publicar não é verificar: o documento é impresso e o código de saída é 0 mesmo quando o código
tem achados. Peça-os com uma execução comum do `koichiro`.

## "GREEN" e "verified" são respostas diferentes

Uma anotação não é uma prova, e o resultado de cobertura diz isso:

| | o que significa |
|---|---|
| `GREEN (contracted)` | as fronteiras estão declaradas — seguro *dados* os contratos em que se apoia |
| `verified` | todo o seu fecho de dependências com contrato também está coberto: nada aceito por confiança |
| `trusted frontier` | os chamados não cobertos em que um GREEN se apoia atualmente — cubra-os para fechá-lo |
| `@unsafe vouches` | os locais onde o autor afirmou o que o koichiro não pôde verificar, cada um com o código do achado que suprimiu |

`verified` é um subconjunto estrito de `GREEN`. Declarar um contrato em um chamado não coberto
move uma função de RED para GREEN e coloca esse chamado na fronteira de confiança; um `@unsafe`
que de fato suprime um achado mantém a função GREEN e fora de `verified` definitivamente, com o
local nomeado. Assim, uma operação que o koichiro não consegue verificar nunca pode aparecer como
verificada só porque alguém a anotou. Tudo isso está em `--format=json` (`green`, `verified`,
`trustedFrontier`, `unsafeVouches`, e `flows` por ponto de entrada com seus `blockers`).

```sh
koichiro --compile-commands=build/compile_commands.json src/img.c
koichiro --project=build/compile_commands.json          # the whole project, one closure
koichiro --emit-contracts src/*.c                       # publish the contract set instead
koichiro --format=json src/*.c
koichiro foo.cpp -- -Iinclude -DDEBUG
```

O documento JSON é `{ "version", "tool", "findings": [ { "file", "line",
"code", "severity", "message" } ], "coverage", "scope" }`; os códigos são estáveis e a ordem é determinística. Falhas
de leitura/análise aparecem como achados `PARSE_ERROR`.
`scope` lista, para cada arquivo analisado, quais verificações rodaram em quais funções: para cada uma de
`ownership`, `bounds`, `locks`, `initialisation` e `taggedUnions`, um `mode` que é `file` (todas as funções),
`functions` (algumas, com as demais nomeadas em `unchecked`) ou `off`, além dos blocos adotados com `@koichiro`
dentro de funções que de resto não são verificadas. Um arquivo sem achados está limpo apenas dentro desse
escopo; a saída de texto o mostra abaixo de cada arquivo.

## Anotações

Os recursos são declarados em comentários e referenciados por um nome com escopo, único no
projeto. A obrigação recai sobre a *alocação* (sua "origem"), não sobre a variável: as cópias a
aliasam, os ponteiros interiores derivam dela, e um `free` / move a quita. Os ramos se fundem de
forma sólida (um estado é possível após uma junção se for possível em *qualquer um* dos caminhos
— liberar em apenas um caminho deixa, portanto, um vazamento no outro).

```c
/* @mem demo::buf { size: n, free: free, owner: p } */
char *p = malloc(n);     // alloc of demo::buf (p is the owner)
char *r = p + 16;        // interior pointer — inferred, must not be freed
consume(p);              // use
sink(p);  // @move demo::buf   — obligation transferred out; p is now moved-from
```

- **alocação**: uma inicialização / atribuição cujo lado direito é da família `malloc` ou um
  `new` de C++ vincula a obrigação à variável de destino.
- **liberação**: `free(p)` ou `delete`/`delete[] p` em C++.
- **interior**: `p + off` deriva um ponteiro interior na mesma origem.
- **alias**: `q = p` faz de `q` um alias da origem de `p`.
- **copy**: `// @copy <resource>` em uma atribuição marca uma cópia *profunda* — um novo objeto
  possuído independente, com sua própria obrigação, e não um mero alias.
- **move**: uma chamada em uma linha com `// @move` transfere a obrigação para fora.
  Numa atribuição ou inicialização (`y = x;  // @move`) o destino assume o objeto e o nome `x` é
  abandonado: usá-lo depois é `USE_AFTER_MOVE`.
- **unsafe**: `// @unsafe` em uma linha a coloca em quarentena — os achados ali são suprimidos
  (você assume a responsabilidade). Um `@unsafe` que não cobre nada é reportado como
  `STALE_UNSAFE`, como um lint-disable não utilizado.
- **segurança de nulo**: `// @nullable` (ou `@nonnull`) em uma declaração marca se um ponteiro
  pode ser nulo; dereferenciar um ponteiro nullable sem uma verificação de nulo (`if (p)`,
  `if (p != NULL)`, `return` antecipado) é `NULL_DEREF` — a disciplina `Option<T>`, sensível ao
  fluxo com estreitamento por ramo.
- **contrato frees**: `// @frees(param)` acima de uma função declara que ela libera aquele
  argumento. Os pontos de chamada então tratam a chamada como liberando-o (compondo com
  double-free / vazamento), e o próprio corpo da função é verificado — se ela de fato não liberar
  o parâmetro, isso é `CONTRACT_NOT_HONORED` (intenção declarada vs. implementação, que uma
  ferramenta sem anotações não consegue verificar).
- **retorno must-use**: `// @must_use` acima de uma função declara que seu resultado deve ser
  consumido; uma chamada cujo valor é descartado (uma instrução isolada, não atribuída /
  retornada / passada / testada) é `UNUSED_MUST_USE` — a disciplina `#[must_use]` para códigos
  de erro ignorados e alocações vazadas.
- **parâmetro exclusivo**: `// @unique(param)` acima de uma função declara que, durante uma
  chamada, nenhum outro argumento alcança o objeto para o qual `param` aponta (o que `restrict`
  promete em C e nenhum compilador verifica). Em cada chamada o argumento é comparado com cada
  outro argumento ponteiro: o mesmo objeto é `UNIQUE_ALIASED`, e um par que nada mostra ser
  distinto é `UNIQUE_UNPROVEN`. Variáveis distintas, membros distintos de uma mesma struct,
  alocações separadas feitas no chamador e um parâmetro que o próprio chamador declara
  `@unique` são distintos. No corpo, guardar o ponteiro ou uma cópia onde ele sobrevive à
  chamada é `UNIQUE_ESCAPES`.
- **devolvido após a chamada**: `@borrows(param)` e `@unique(param)` prometem ambos que nada
  retém o ponteiro depois que a chamada termina, e o corpo é verificado quanto a isso. Guardar
  o ponteiro ou uma cópia em uma variável global, um campo ou através de outro ponteiro é
  `BORROW_ESCAPES` / `UNIQUE_ESCAPES`; também o é passá-lo a uma função cujo parâmetro não faz
  a mesma promessa (`@borrows` ou `@unique`, verificada por sua vez no corpo dessa função). As
  funções de leitura e escrita da biblioteca C (`memcpy`, `strlen`, `printf`, …) e as funções
  de liberação declaradas são conhecidas.

### Vocabulário de goto (opcional — declare a intenção estruturada de um goto)

Gotos comuns para frente são modelados automaticamente (sem anotação): uma escada de limpeza para
frente (`if(!p) goto fail; … fail: free()`) é analisada via join-merge, e um goto para frente
saindo de um laço/switch para um rótulo de limpeza é admitido. Um goto-laço *para trás*, um salto
para um rótulo aninhado, ou um goto computado permanece recusado (`UNSTRUCTURED_GOTO`) — sólido
por recusa. O vocabulário opcional permite declarar o significado estruturado de um goto, de modo
que o koichiro o modele e verifique cruzadamente a forma:

- `// @goto_noreturn` em um rótulo marca um término que não retorna (abort / exit / longjmp): um
  caminho que o alcança termina, então suas obrigações ainda possuídas são quitadas — um caminho
  de abort não é um vazamento (suprime falsos vazamentos em caminhos de error-abort).
- `// @goto_finally` em um rótulo marca o funil de convergência da limpeza. Disciplina opt-in de
  funil único: uma saída que ainda possui um recurso *sem* passar pelo funil é
  `FINALLY_BYPASSED` (`goto <funnel>` para que a liberação aconteça ali). A completude da fusão
  na convergência é a análise inferida usual.
- `// @goto_backward` em um goto o declara como uma back-edge de laço: um goto-laço simples é
  reestruturado em um do-while e analisado pelo ponto fixo limitado (para que perigos entre
  iterações sejam capturados), em vez de ser recusado.

### Limites (`@spatial`)

`// @spatial` acima de uma função ou no nível do arquivo ativa o eixo de limites para esse
escopo. Um parâmetro escalar não confiável que indexa um buffer, ou dimensiona uma escrita como
`memcpy`, precisa ter uma verificação de limite presente no caminho — uma guarda `if`, uma
condição de laço, `% n`, um clamp ou uma máscara — caso contrário é `UNVALIDATED_INDEX` /
`UNVALIDATED_SIZE`. A verificação precisa cobrir o buffer (`INAPPROPRIATE_BOUND` se estiver
presente mas for frouxa demais), um índice com sinal também precisa de `i >= 0`
(`INDEX_MAYBE_NEGATIVE`), e a aritmética da guarda não pode dar a volta (wrap): `i + 4 <= n` com
um `i` sem sinal não é aceito; `n >= 4 && i <= n - 4` é. O koichiro procura a verificação no
caminho; ele nunca remove uma.

O koichiro lê um índice ou um comprimento como uma variável mais ou menos uma constante (`buf[i]`,
`buf[i + 1]`, `buf[i++]`, `*(p + i)`), uma constante, ou `x % K` / `x & K`. Qualquer outra forma —
um produto, uma chamada, duas variáveis, uma leitura aninhada — não pode ser associada a nenhuma
verificação e é reportada: guarde o valor numa variável e limite essa variável. Um índice ou um
comprimento constantes também são comparados com o tamanho do buffer: num buffer de tamanho
variável (`buf[0]` sobre `malloc(n * …)`) é preciso mostrar que o tamanho basta, por uma
verificação no caminho (`if (n >= 1)`) ou por um `@invariant(n >= 1)` declarado.

- `// @counted_by(<buf>: <len>)` acima de uma função dá a um parâmetro ponteiro o seu tamanho,
  também como campo (`b->buf: b->cap`) ou como máscara de buffer circular (`b->mask + 1`).
- `// @invariant(<field> <rel> <size>)` declara um invariante de estrutura de dados (por exemplo
  `parser->toknext <= num_tokens`). O campo passa então a ser protegido: toda escrita nele precisa
  de `// @maintains(...)`, que o koichiro verifica (`UNGUARDED_INVARIANT_WRITE`,
  `INVARIANT_NOT_MAINTAINED`), e um índice limitado pelo campo é coberto por meio da relação.
- `// @invariant(<param> >= <K>)` ou `// @invariant(<param> <rel> <param>)` acima de uma função
  declara o que o corpo dela supõe dos parâmetros (`@invariant(n >= 2)`,
  `@invariant(next <= num)`). O koichiro verifica isso em cada chamada dentro de código `@spatial`:
  é preciso mostrar que os argumentos o satisfazem — por uma verificação no caminho, por
  constantes ou pelo invariante declarado do chamador —, senão a chamada é
  `INVARIANT_NOT_MAINTAINED`.

### Referências a armazenamento gerenciado (`@refcheck`)

- `// @refcheck` acima de uma função ou no nível do arquivo: uma variável local que guarda um
  ponteiro, uma referência, um iterador ou uma visão para dentro de armazenamento gerenciado por
  outro objeto (`p = buf->data`, `&v[0]`, `v.begin()`, `s.c_str()`) é seguida ao longo de cada
  caminho. Usá-la após uma chamada que pode ter realocado ou liberado esse armazenamento é
  `REF_INVALIDATED` quando a chamada declara isso ou é sabido que o faz (`realloc`, `free`, os
  métodos dos contêineres padrão), e `REF_UNPROVEN` quando a chamada recebe um ponteiro ou uma
  referência modificável ao objeto e nada declara. Obtenha o ponteiro de novo após a chamada.
- O que é seguido: variáveis ponteiro, referência e iterador; um valor de estrutura ou classe com
  um membro ponteiro (uma fatia, um cursor — o resultado de uma função, ou uma cópia); visões (`string_view`, `span`),
  também quando construídas a partir de suas partes; um ponteiro guardado em um membro de uma
  estrutura local ou em um array local (cada membro e cada elemento separadamente; um elemento alcançado com um
  índice não constante pode ser qualquer um deles); e closures — uma lambda guarda uma cópia do que captura por valor, lê o que captura
  por referência quando seu corpo executa, e seu corpo é lido onde quer que a closure seja usada.
- `// @invalidates(...)` acima de uma função declara o que ela pode realocar ou liberar:
  parâmetros (`this` para um método) e variáveis globais pelo nome, sem nada entre os parênteses
  se não houver nada (`invalidates:` em um bloco `@contract` para uma biblioteca). A declaração
  é completa — a função não faz isso a mais nada — e seu corpo é verificado contra ela: liberar
  ou realocar algo que ela não nomeia, ou chamar uma função que pode fazê-lo, é
  `REF_NOT_PRESERVED`. `// @preserves(param)` diz o mesmo de um parâmetro. Uma função do
  programa que nada declara pode realocar qualquer armazenamento atrás de um ponteiro, quer lhe
  seja passado ou não (por uma variável global, ou outro ponteiro para o mesmo objeto); um
  ponteiro mantido através de sua chamada é `REF_UNPROVEN`. Um parâmetro `const` não é uma
  promessa. As funções da biblioteca C são conhecidas.
- Um objeto que é realocado pode ser aquele para dentro do qual outro ponteiro aponta: em
  `f(struct Buf *a, struct Buf *b)`, um ponteiro para dentro de `a` não é seguro através de uma
  chamada que realoca `b`, nem de uma que realoca aquilo para que uma variável global aponta.
  `// @distinct(a, b)` acima da função declara que os parâmetros e variáveis globais nomeados
  são objetos diferentes, e cada chamada é verificada: o mesmo objeto passado para dois deles é
  `DISTINCT_ALIASED`, um par do qual nada mostra que difere é `DISTINCT_UNPROVEN`. O
  armazenamento que pertence apenas à função — um array local, um contêiner local — está fora
  do alcance de qualquer função chamada.
- `// @returns_into(param)` acima de uma função declara que seu resultado aponta para dentro de
  armazenamento alcançado através de `param`; a cópia do chamador é então seguida como um
  ponteiro lido do objeto (`// @returns_into()`: para dentro de nenhum de seus argumentos;
  `returns_into:` em um bloco `@contract`). Uma função que retorna tal ponteiro sem declará-lo é
  `REF_RETURN_UNDECLARED`. O resultado de uma função que nada declara pode apontar para dentro
  do que qualquer argumento ponteiro guarda: usá-lo depois que esse argumento é invalidado é
  `REF_UNPROVEN`. Sabe-se que `strchr`, `memcpy` e semelhantes retornam um ponteiro para dentro
  do bloco de seu argumento.

### Contagem de referências (`@refcounted`)

Como a memória é gerenciada é escolha do programa; o koichiro verifica se a disciplina escolhida é
seguida. Um tipo cujos objetos são compartilhados por contagem de referências é declarado uma
vez, junto ao tipo:

```c
// @refcounted Buf { count: refs, retain: buf_retain, release: buf_release }
typedef struct Buf { int refs; int len; } Buf;

// @owns
Buf *buf_new(int len);          /* quem chama recebe uma cota */
void buf_retain(Buf *b);        /* toma mais uma */
// @frees(b)
void buf_release(Buf *b);       /* devolve uma; libera ao chegar a zero */
```

Cada detentor de um ponteiro possui uma *cota*. O koichiro acompanha, em cada caminho de cada
função, as cotas que essa função detém:

- Uma cota é tomada pela função de retenção, ao receber o resultado de uma função `@owns`, ou
  ao chegar em um parâmetro declarado `@frees` / `@moves`. É cedida pela função de liberação,
  ao armazenar o ponteiro (o local passa a deter a cota), ao entregá-lo a um parâmetro
  `@frees` / `@moves`, ou ao devolvê-lo de uma função `@owns`. Qualquer outro parâmetro é
  emprestado: a cota de quem chama mantém o objeto vivo durante a chamada.
- Ceder uma cota que a função não detém é `COUNT_OVER_RELEASE` (`COUNT_NO_SHARE` quando é
  armazenada, entregue ou devolvida); uma ainda detida em uma saída é `COUNT_LEAK`; usar o
  objeto quando nada conhecido o mantém vivo é `COUNT_USE_AFTER_RELEASE`. Um ponteiro lido do
  armazenamento não traz cota: pode ser usado até a próxima chamada que possa liberar a
  armazenada, e passado a outra função somente depois de tomar uma.
- Um ponteiro armazenado detém a sua cota: atribuir sobre um que ainda pode conter um ponteiro
  é `COUNT_SLOT_OVERWRITTEN`, deixá-lo no lugar depois de liberá-lo é `COUNT_SLOT_DANGLING`.
  Ler o ponteiro antigo em uma variável local antes de substituí-lo, e
  `dst = src; src = NULL;`, são movimentações e são acompanhadas como tal.
  Desalocar o armazenamento onde um ponteiro é guardado — `free(h)` com `h->buf` ainda no
  lugar — perde a participação do mesmo modo e é `COUNT_LEAK`: libere antes cada ponteiro. Os
  elementos de um array ou de uma tabela contam como liberados quando um laço os liberou um a
  um; o koichiro não verifica se o laço alcança todos os elementos. Em C++ vale o mesmo para
  `delete` e `delete[]`; uma classe que declara o próprio destrutor libera ali os seus membros,
  e é o destrutor que é verificado.
- As funções de retenção e de liberação são verificadas contra a declaração: exatamente um
  incremento (`COUNT_RETAIN_MISMATCH`), exatamente um decremento, e o objeto liberado
  exatamente onde a contagem decrementada é constatada como zero (`COUNT_RELEASE_MISMATCH`). A
  função que aloca um objeto define a sua primeira contagem; qualquer outra escrita no
  contador é `COUNT_DIRECT_WRITE`, e liberar diretamente um objeto compartilhado é
  `COUNT_DIRECT_FREE`. `destroy: f` na declaração nomeia um auxiliar ao qual a função de
  liberação entrega o objeto em zero.
- Contadores simples e atômicos (`atomic_fetch_add` / `atomic_fetch_sub`, os builtins
  `__atomic_*` e `__sync_*`) são lidos; assim como funções-membro de C++ (`p->AddRef()`,
  `delete this`), em que um objeto criado com `new` começa com a contagem que a sua classe lhe
  dá.
- O que a verificação não consegue acompanhar é `COUNT_UNPROVEN`, nunca presumido inofensivo:
  um ponteiro contado passado a uma função sem corpo e sem contrato, o seu endereço tomado, um
  detentor copiado por inteiro (`*dst = *src`, `memcpy`), um `goto` para trás.

### Inicialização (`@initcheck`) e uniões etiquetadas (`@typecheck`)

- `// @initcheck` acima de uma função ou no nível do arquivo: um local escalar ou ponteiro
  declarado sem inicializador precisa ser atribuído em todos os caminhos antes de ser lido, caso
  contrário `USE_OF_UNINITIALIZED`.
- `// @typecheck` mais `// @variant(<member>: <tag> == <value>)` por membro da união: usar um
  membro em um caminho onde sua etiqueta não está provada (`if (n->tag == 1)`, ou `case 1:` sobre
  a etiqueta) é `TYPE_CONFUSION`.

### C++

`// @raii` (ou `// @raii(Name)`) marca uma classe cujo destrutor libera o que ela possui, e o
koichiro verifica que o destrutor o faz: um membro alocado num construtor, na sua lista de inicialização
ou por um inicializador de membro padrão, e que nenhum destrutor próprio da classe libera (nenhum
escrito, ou `= default`, deixa o do compilador, que não libera nada), é um `LEAK`. Um destrutor cuja
classe tem um construtor definido em outro arquivo é `RAII_CONSTRUCTOR_ELSEWHERE`: o que liberar não
está à vista. Copiar tal classe sem operações de cópia próprias é
`MISSING_COPY_CONTROL`, e um `operator=` que libera antes de ler sua origem é
`SELF_ASSIGN_UNSAFE`. Excluir um objeto derivado por meio de uma classe base sem destrutor
virtual é `DELETE_NONVIRTUAL_BASE`. `std::unique_ptr` / `std::shared_ptr`, `std::move`, `.get()` /
`.release()` / `.reset()`, lambdas e caminhos de exceção (`LEAK_ON_THROW`, `try` / `catch`,
`noexcept` / `// @nothrow`) são modelados. A linguagem não define o que contém um objeto de uma classe do qual se moveu; lê-lo — um
`std::string`, um contêiner, uma classe do programa — antes de o atribuir de novo é
`USE_AFTER_MOVE` (para as classes da biblioteca padrão, `clear()` também conta). Uma classe que
define o estado em que fica declara-o com `// @valid_after_move` (ou
`// @valid_after_move(Name)`), e o koichiro verifica isso no construtor de movimento e na
atribuição por movimento da classe: uma declaração que não pode ser estabelecida não tem efeito, e
`VALID_AFTER_MOVE_NOT_ESTABLISHED` diz porquê. Dados simples mantêm o valor e não são seguidos. A referência completa é servida pelo servidor MCP como
`koichiro://annotations` ([fonte](mcp/src/annotations.ts)).

### Saltos não locais (`setjmp` / `longjmp`)

`longjmp` sai de uma função sem executar nada do que vem depois: nenhum código de limpeza e, em
C++, nenhum destrutor. O koichiro trata uma chamada a `longjmp` / `siglongjmp` como uma saída assim, e
uma chamada a uma função declarada `// @longjmps` como uma saída possível:

- um proprietário bruto ainda mantido ali é `LEAK_ON_LONGJMP`;
- em C++, um objeto em escopo com destrutor não trivial é `LONGJMP_SKIPS_DESTRUCTOR` (o C++ torna
  esse salto comportamento indefinido). Se um destrutor é trivial é perguntado ao clang:
  `std::string` é reportado e `std::array<int, 3>` não;
- uma função que pode chegar a um longjmp, diretamente ou por um chamado `@longjmps`, sem declarar
  ela mesma `@longjmps` é `UNDECLARED_LONGJMP`, de modo que a declaração sobe até cada chamador.

Uma função de biblioteca que você não pode editar é declarada pelo nome em um cabeçalho overlay:
`// @longjmps(png_error)` ou `// @contract png_error { longjmps }`.

Um `if` ou um `switch` cuja condição inteira é um setjmp é onde aterrissa um longjmp para `b`:
`if (setjmp(b))`, `!setjmp(b)`, `setjmp(b) == 0` / `!= 0` ou `switch (setjmp(b))`, em que o case 0
é o primeiro retorno e os demais casos são onde um salto aterrissa. Pode estar em qualquer
profundidade da função. Cada chamada que pode saltar para `b` é um caminho para o código onde ele
aterrissa, e o koichiro analisa esse código, e o que vem depois dele, a partir de todos esses
caminhos: uma liberação que não bate em algum deles é reportada como em qualquer outro caminho, por
exemplo um `DOUBLE_FREE` quando o salto vem depois de a memória ter sido liberada. Um salto volta a
um setjmp executado antes dele: mais acima no código, ou mais abaixo dentro de um laço que envolve
ambos. Quando nenhum foi executado com certeza (um setjmp dentro de um bloco `if`, ou a primeira
iteração de um laço), o salto também pode sair da função, e é verificado também como uma saída. Se
um salto vai para `b` é lido do seu jmp_buf declarado, escrito como uma expressão em que `$N` ou um
nome de parâmetro representa o argumento da chamada:

```c
/* @contract png_error { longjmps: png_jmpbuf($1) } */   // em um cabeçalho overlay
// @longjmps_to(parse_fail)                               // inline, acima de uma declaração
```

Um salto para outro buffer sai da função; um salto cujo buffer não está declarado é
`UNKNOWN_LONGJMP_TARGET`, e um buffer declarado para o qual o corpo não salta é
`LONGJMP_TARGET_MISMATCH`. Uma variável local não `volatile`, alterada entre o setjmp e o salto
e depois lida num caminho que o salto percorre — no ramo de aterrissagem ou depois dele — antes de
ser atribuída de novo, é `SETJMP_CLOBBERED`: seu valor ali é indeterminado. Um setjmp em qualquer
outra forma (uma instrução de expressão, a condição de um laço, uma atribuição ou dentro de um
bloco `try`) é `UNSUPPORTED_SETJMP`.

### Anotações de concorrência (verificadas sob `@threadsafe`, consultivas fora dele)

Em um escopo `@threadsafe` (função ou arquivo) elas são **verificadas**, default-red, pela
passagem de typestate de lock mantido:

- `// @guarded_by(<field>: <lock>)` (em uma função) ou `// @guarded_by(<lock>)` (em um membro de
  struct): um acesso sem o lock comprovadamente mantido é `UNGUARDED_ACCESS`; tomar o endereço do
  campo guardado é `GUARDED_ESCAPE`.
- Um campo de uma struct que também contém um lock, sem nenhuma declaração, é
  `UNDECLARED_SHARED_FIELD`. Declare-o `@guarded_by`, ou `// @set_once` se for escrito antes de o
  objeto ser compartilhado e depois apenas lido (uma escrita posterior é `SET_ONCE_WRITTEN`).
  Locks, variáveis de condição, atômicos e campos `const` não precisam de declaração.
- `// @unshared(<parâmetro>)` em uma função: nenhuma outra thread alcança esse objeto durante a
  chamada (está sendo montado ou desmontado), então seus campos não precisam de lock ali. Todo
  chamador é verificado: com um objeto possivelmente compartilhado a chamada é `NOT_UNSHARED`. Nada é
  aceito por confiança: um objeto criado pelo chamador é dele até ser guardado ou dado a uma thread,
  e de novo quando todas essas threads terminam em join (`pthread_create` / `pthread_join`, também
  com um array de threads).
- Uma variável local usada, ou abandonada por um `return`, enquanto uma thread que recebeu seu
  endereço ainda pode estar em execução é `LENT_TO_THREAD`.
- Uma struct sem lock, ou uma variável que toda thread alcança, sem declaração é
  `UNDECLARED_SHARED_DATA`, uma vez por tipo e função. Coloque o código que a usa sob um lock entre
  `// @lock_start(<nome>: <lock>)` e `// @lock_end(<nome>)`: o que ele usa fica declarado como
  protegido por esse lock, ali e no resto do arquivo. Arquivos analisados juntos são comparados:
  outros nomes para os mesmos dados, ou outro lock para o mesmo nome, é `LOCK_SECTION_MISMATCH`. Sem
  nome: `// @lock_start(<lock>)` … `// @lock_end(<lock>)`.
- `// @confined` em uma struct ou variável assim: uma thread por vez a usa. `CONFINED_SHARED` se um
  objeto é usado enquanto uma thread o tem ou após ser guardado para outras, ou se as chamadas
  mostram que mais de uma thread alcança a variável. `// @confined(<Nome>)` indica uma struct que
  você não pode anotar.
- Um ponteiro simples (`int *p`) é tão protegido quanto aquilo de onde foi tirado: de um campo
  `@guarded_by` precisa do mesmo lock, de um campo `@set_once` só pode ser lido. O lock de
  `@guarded_by` também pode ser global ou uma `@lock_class`.
- balanço de locks: `LOCK_LEAKED` / `DOUBLE_LOCK` / `UNLOCK_WITHOUT_LOCK` / `LOCK_NOT_FOLLOWED`.
- `// @acquires(<lock>)` / `// @releases(<lock>)`: verificados no corpo (`LOCK_NOT_ACQUIRED`) e
  consumidos nos pontos de chamada; `// @requires_lock(<lock>)` em um chamado:
  `REQUIRED_LOCK_NOT_HELD`.
- `// @lock_order(<a> < <b>)`: `LOCK_ORDER_VIOLATION` (deadlock AB-BA — uma garantia que o Rust
  não oferece); declarações conflitantes são `LOCK_ORDER_CONFLICT`. `// @lock_class(<X>)` nomeia
  a identidade de um lock para que ordens e contratos coincidam entre funções e arquivos; duas
  instâncias de uma mesma classe precisam de uma ordem canônica (`SAME_CLASS_NO_ORDER`).
- `// @calls(<fn>, ...)` em um ponteiro de função: seus alvos declarados; uma chamada indireta
  não declarada sob um lock é `UNDECLARED_INDIRECT_CALL`, uma atribuição fora do conjunto
  `UNDECLARED_FN_TARGET`.

Fora de um escopo `@threadsafe`, o koichiro as analisa e as emite com `severity: "advisory"`
(`GUARDED_BY`, `REQUIRES_LOCK`, `ACQUIRES`, `RELEASES`, `LOCK_ORDER`); **achados consultivos
nunca bloqueiam o build** — são diretivas para um revisor IA/humano. `// @llm <freeform>`
→ `LLM_REVIEW` é uma instrução em texto livre dizendo ao revisor o que verificar.

### Mini-formato (fixtures do motor)

```
@mem <scoped::name> { size: <id>, free: <id>, owner: <id> }
alloc <var> <resource> | copy <dst> <src> | interior <dst> <src> <off>
use <var> | free <var> | move <var> | if / else / endif
```

## Detectado hoje

Determinístico (`error` / `warning`): `DOUBLE_FREE`, `USE_AFTER_FREE`,
`USE_AFTER_MOVE`, `LEAK`, `FREE_INTERIOR`, `MOVE_INTERIOR`, `FREE_AFTER_MOVE`,
`MOVE_AFTER_FREE`, `DOUBLE_MOVE`, `WRONG_DEALLOCATOR`, `NULL_DEREF` (de um ponteiro possivelmente
nulo e — dito separadamente — de um que o koichiro sabe que É nulo: `free(p); p = NULL; *p`, ou uma
leitura após uma liberação declarada como retornando NULL), `CONTRACT_NOT_HONORED`,
`OWNED_RETURN_UNPROVEN`, `UNUSED_MUST_USE`, `DANGLING_RETURN` (retorno de um ponteiro para um local / de um ponteiro
liberado), `BORROW_FREED` (um objeto `@borrows` / de arena liberado individualmente),
`BORROW_OUTLIVES_OWNER` (uso após o proprietário / a arena deixar de existir),
`UNCONTRACTED_ESCAPE` / `UNCONTRACTED_RELEASE` (um ponteiro possuído cruza uma fronteira de
chamado / liberação que não declara contrato de propriedade — a disciplina default-red),
`UNSTRUCTURED_GOTO` (um goto para trás / aninhado / computado que o koichiro se recusa a modelar),
`LOOP_FIXPOINT_LIMIT` (um laço cuja análise não converge dentro do limite de iterações, recusado
em vez de julgado com uma visão incompleta),
`LEAK_ON_THROW` (C++: um proprietário bruto ainda mantido onde um chamado sem garantia de
nothrow — ou um `new` simples — pode desempilhar; proprietários RAII estão isentos, `noexcept` /
`@nothrow` / `-fno-exceptions` são as provas; dentro de um `try`, as saídas por desempilhamento
chegam aos handlers, que são verificados a partir de sua junção),
`LEAK_ON_LONGJMP` / `LONGJMP_SKIPS_DESTRUCTOR` / `UNDECLARED_LONGJMP` (um proprietário bruto, ou em
C++ um objeto com destrutor não trivial, ainda em escopo onde uma chamada pode fazer `longjmp`; uma
função que pode chegar a um longjmp sem declarar `@longjmps`), `UNKNOWN_LONGJMP_TARGET` / `LONGJMP_TARGET_MISMATCH` (um salto cujo jmp_buf não está declarado, ou
não é o declarado), `SETJMP_CLOBBERED` (uma variável local não volatile lida onde um longjmp
aterrissa), `UNSUPPORTED_SETJMP` (um `setjmp` em uma forma que o koichiro não modela),
`FINALLY_BYPASSED` (uma saída possuidora contorna um funil `@goto_finally` declarado),
`BORROW_ESCAPES` (o corpo guarda um ponteiro `@borrows`, ou o passa a uma função que poderia
fazê-lo),
`DISTINCT_ALIASED` / `DISTINCT_UNPROVEN` (objetos declarados `@distinct` que são, ou podem ser,
o mesmo),
`COUNT_OVER_RELEASE` / `COUNT_NO_SHARE` / `COUNT_LEAK` / `COUNT_USE_AFTER_RELEASE` / `COUNT_SLOT_OVERWRITTEN` /
`COUNT_SLOT_DANGLING` / `COUNT_DIRECT_WRITE` / `COUNT_DIRECT_FREE` / `COUNT_RETAIN_MISMATCH` /
`COUNT_RELEASE_MISMATCH` / `COUNT_UNPROVEN` (as cotas de um tipo declarado `@refcounted`),
`UNIQUE_ALIASED` / `UNIQUE_UNPROVEN` / `UNIQUE_ESCAPES` (um parâmetro `@unique` que outro
argumento alcança, ou que o corpo guarda),
`FREE_NONHEAP` (um `free` de um ponteiro para a pilha ou outro armazenamento fora do heap),
`BORROW_MOVED` / `UNCONTRACTED_MOVE` (um move a partir de um empréstimo, ou para um chamado que
não declara recebimento), `REALLOC_UNVERIFIED` / `REALLOC_SELF_REASSIGN` (um `realloc` cujo
resultado não é resolvido antes do uso, ou cujo único handle é sobrescrito),
`MISSING_COPY_CONTROL` / `SELF_ASSIGN_UNSAFE` / `DELETE_NONVIRTUAL_BASE` / `RAII_CONSTRUCTOR_ELSEWHERE` (C++), `UNSUPPORTED_CONSTRUCT` (uma alocação ou
liberação em uma construção que o koichiro não modela, recusada em vez de descartada), mais as
verificações de higiene `UNKNOWN_RESOURCE` / `STALE_UNSAFE`. Sob os eixos opt-in:
`UNVALIDATED_INDEX`, `UNVALIDATED_SIZE`, `INAPPROPRIATE_BOUND`, `INDEX_MAYBE_NEGATIVE`,
`UNGUARDED_INVARIANT_WRITE`, `INVARIANT_NOT_MAINTAINED` (`@spatial`), `USE_OF_UNINITIALIZED`
(`@initcheck`), `REF_INVALIDATED`, `REF_UNPROVEN`, `REF_RETURN_UNDECLARED`, `REF_RETURN_UNPROVEN`, `REF_NOT_PRESERVED` (`@refcheck`), `TYPE_CONFUSION` (`@typecheck`), e `UNGUARDED_ACCESS`, `GUARDED_ESCAPE`,
`UNDECLARED_SHARED_FIELD`, `SET_ONCE_WRITTEN`, `UNDECLARED_SHARED_DATA`, `CONFINED_SHARED`, `NOT_UNSHARED`, `LENT_TO_THREAD`, `LOCK_SECTION_MISMATCH`, `LOCK_NOT_FOLLOWED`,
`LOCK_LEAKED`, `DOUBLE_LOCK`, `UNLOCK_WITHOUT_LOCK`, `LOCK_NOT_ACQUIRED`,
`REQUIRED_LOCK_NOT_HELD`, `LOCK_ORDER_VIOLATION`, `SAME_CLASS_NO_ORDER`,
`UNDECLARED_INDIRECT_CALL`, `UNDECLARED_FN_TARGET`, `FN_TARGET_UNPROVEN`, `FN_TARGETS_NOT_KEPT` (`@threadsafe`). Os laços
(`for`/`while`/`do` e goto-laços declarados) são analisados por um **ponto fixo limitado** até a
convergência, de modo que perigos entre iterações são capturados; `break`/`continue` e escadas de
limpeza com goto para frente são modelados; os vazamentos são verificados em cada saída de
função.

Consultivo (severidade `advisory`, nunca bloqueia — para a camada de revisão): `GUARDED_BY`,
`REQUIRES_LOCK`, `ACQUIRES`, `RELEASES`, `LOCK_ORDER`, `LOCK_ORDER_CONFLICT`,
`LLM_REVIEW`, `ESCAPE_UNCHECKED` (propriedade armazenada em um campo que o koichiro não rastreia —
a fronteira é exposta, não descartada silenciosamente), `POSSIBLE_DOUBLE_FREE` /
`POSSIBLE_USE_AFTER_FREE` (um chamado sem contrato cujo corpo visível libera o argumento — uma
pista até que `@frees` seja declarado, o que o confirma), `CONTRACT_UNBOUND` (um contrato que
nomeia um parâmetro que a assinatura não tem), e `UNKNOWN_VAR` (o koichiro não tem origem registrada
para um handle naquele ponto, então nada é verificado ali — um alarme sobre a própria
contabilidade do koichiro, nunca uma afirmação sobre o código).

## Demonstrado: `unsafe` em Rust → verificado, sem `@unsafe`, no koichiro

Uma lista duplamente encadeada com retro-referências (`prev` *e* `next`) precisa de ponteiros
brutos `unsafe` no Rust seguro (ou `Rc<RefCell<…>>`/`Weak`, que são verificados em *tempo de
execução*): o borrow checker não consegue expressar a propriedade compartilhada e cíclica dos
elos — a própria `LinkedList` da std é construída com `unsafe`.

A mesma estrutura sob a disciplina `@arena` do koichiro ([`demo/dll.c`](demo/dll.c)) verifica como
**segura em memória sem nenhum `@unsafe`**:

```
$ koichiro demo/dll.c
demo/dll.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

Cada nó vive na arena, os ponteiros cíclicos `prev`/`next` compartilham o tempo de vida da
arena, nenhum nó é liberado individualmente, e nada é usado após a região ser destruída — tudo
verificado estaticamente, em todos os caminhos. Onde o Rust seguro força `unsafe` para
*expressar* as referências cíclicas, o koichiro as *verifica* sob uma disciplina declarada e
verificada.

**Escopo honesto.** Isto é segurança de memória (sem use-after-free / double-free / vazamento /
use-after-region-free / liberação individual) sob a disciplina `@arena` *declarada* — **não** a
garantia completa do Rust: não impõe aliasing-XOR-mutação (`&mut`) nem ausência de data races, e
a arena troca memória (a região inteira é liberada de uma vez) pela simplicidade. A afirmação é
estreita e real: o koichiro pode *hospedar uma disciplina* (propriedade por região) sob a qual esse
padrão é estaticamente verificável, onde uma linguagem de modelo único precisa recorrer a
`unsafe`. Compare com [`demo/vec.c`](demo/vec.c) (um equivalente a `Vec<i32>`): um `malloc`
manual armazenado em um campo de struct verifica limpo mas levanta um **consultivo**
`ESCAPE_UNCHECKED` — a propriedade do campo é honestamente sinalizada como não verificada, e não
passada silenciosamente.

## Alocado de um lado, liberado do outro

A forma de liberar um objeto tem de corresponder à forma como foi alocado, também quando as duas
coisas acontecem em arquivos ou linguagens diferentes. Uma família nomeia as funções que produzem
o recurso e as liberações que aceita; quando uma dessas funções está definida num arquivo da
mesma execução, o koichiro sabe o que ela realmente devolve, e o que uma função de liberação
realmente chama, e compara a declaração com isso:

```cpp
// lib.c aloca com malloc:   /* @owns */ int *make_node(void) { … malloc … }
// @allocator node { alloc: make_node, free: delete }
```

```
user.cpp:7: error: 'node' is declared released with 'delete', but 'make_node' (lib.c:7) returns memory that is released with 'free' — releasing it any other way is undefined behaviour [DEALLOCATOR_MISMATCH]
```

O mesmo vale no sentido inverso — um objeto que um arquivo C++ cria com `new`, declarado como
liberado com `free` noutro lugar — e dentro de um único arquivo (`alloc: malloc, free: delete`).
Uma liberação que passa por invólucros é seguida até ao fim (`retire_node` chama `drop_node`, que
chama `free`). Uma liberação que nenhum arquivo analisado define não pode ser comparada, e nada é
reportado sobre ela.

## Um alocador, muitos destrutores tipados

Projetos reais alocam com um wrapper genérico e liberam por meio de destrutores tipados em torno
dele. Por isso `free:` / `free_returns_null:` aceitam vários nomes de liberação — todos eles
liberações válidas da família, com qualquer outra coisa continuando a ser `WRONG_DEALLOCATOR` — e
`frees_fields:` registra que tal destrutor também libera os campos possuídos do objeto:

```c
// @allocator magick::mem { alloc: AcquireQuantumMemory AcquireKernelInfo …,
//                          free_returns_null: RelinquishMagickMemory DestroyKernelInfo …,
//                          frees_fields: DestroyKernelInfo … }
```

Liberar um contêiner enquanto um campo ainda possui algo é um `LEAK` por padrão — correto para um
`free(s)` simples, errado para um destrutor que existe para liberar o grafo; então é a declaração
que o autoriza, e uma liberação não declarada continua RED.

Declarar os pares no ImageMagick AUMENTA a contagem (689 → 729 nos 95 arquivos), o que é o fecho
avançando para fora e não uma regressão: uma chamada `DestroyKernelInfo(kernel)` era antes uma
fronteira sem contrato — o koichiro não conseguia ver que uma liberação acontecia ali, então nada
que passasse por ela era verificado — e agora é uma liberação que ele verifica, o que por sua vez
pergunta quem possui o objeto. Isso também encontrou um vazamento real: `OrderedDitherImage`
(threshold.c) retorna em uma falha de `SetImageStorageClass` sem o `DestroyThresholdMap` que
todas as outras saídas executam.

*Medido em setembro de 2026 no ImageMagick 7.1.2-27 com o koichiro da época; versões posteriores do koichiro relatam totais diferentes.*

## Contratando código que você talvez não possa editar

Todo contrato acima precisa ficar acima de uma declaração — e um projeto de terceiros não oferece
lugar onde colocá-lo. `@contract` nomeia a função em vez disso, de modo que todo o vocabulário
funciona a partir de um cabeçalho de overlay incluído à força (force-included), feito só de
comentários:

```c
// @contract qsort            { borrows: $1 }
// @contract DestroyKernelInfo { frees: $1 }
// @contract AddValueToSplayTree { borrows: $1, moves: $2 $3 }
```

Os parâmetros são nomeados por POSIÇÃO (`$1`, a partir de 1) além de por nome, o que costuma ser
o necessário: cabeçalhos C frequentemente declaram parâmetros sem nome, e os pontos de chamada que
precisam do contrato veem apenas o protótipo.

É o mesmo contrato, resolvido pela mesma vinculação — então ele é **verificado, não aceito por
confiança**. Uma declaração `frees:` em uma função cujo corpo está na unidade de tradução é
verificada contra ele (`CONTRACT_NOT_HONORED` se não liberar); liberar um parâmetro declarado
`borrows:` é `BORROW_FREED`; e declarar um empréstimo deixa o chamador ainda devendo a
liberação, de modo que um ponteiro entregue e nunca liberado se torna um `LEAK` visível em vez de
uma fronteira indecidível. Um contrato que nomeia um parâmetro que a assinatura não tem não
vincula nada — a fronteira continua RED, a direção segura, com um consultivo `CONTRACT_UNBOUND`
dizendo por quê.

No MagickCore do ImageMagick (95 arquivos, com sua própria linha de compilação), dez declarações
`borrows` em [`demo/imagemagick/koichiro_magick_api.h`](demo/imagemagick/koichiro_magick_api.h) levam
657 achados a 626 e `UNCONTRACTED_ESCAPE` de 249 a 216 — e revelam dois novos `LEAK`s, o que é o
mecanismo funcionando: uma fronteira declarada é uma fronteira decidível. Para uma *fábrica*,
prefira `@allocator` — adicionar o nome à lista `alloc:` de uma família também nomeia o recurso e
seu desalocador, de modo que vazamentos e `WRONG_DEALLOCATOR` também são verificados (só isso
eliminou 16 das 26 liberações sem contrato de xml-tree.c).

*Medido em setembro de 2026 no ImageMagick 7.1.2-27 com o koichiro da época; versões posteriores do koichiro relatam totais diferentes.*

## Listas intrusivas: declare o elo, declare o esvaziamento

A outra lista de C — nós no heap, encadeados por um campo, liberados um de cada vez — não é uma
arena, e é onde o modelo de recursos por local de alocação do koichiro transparece. Todo nó vem de
um único `malloc`, então o koichiro via um recurso onde o programa tem uma cadeia de objetos: uma
liberação em um percurso era lida como liberação "do" recurso e o passo seguinte como um uso após
liberação.

Duas declarações tornam a cadeia verificável, e nenhuma delas é aceita por confiança:

```c
/* @mem t::n { free: free, owner: cur, link: next } */   /* per resource… */
// @list Cluster { link: next }                           /* …or per record TYPE */

/* @drains(head) */
for (cur = head; cur != NULL; cur = nxt) { nxt = cur->next; free(cur); }
```

`link:` diz que o recurso é um NÓ de uma coleção encadeada por esse campo, de modo que um
percurso é outro elemento e não um ponteiro que o koichiro não consegue situar, e uma liberação no
percurso remove um ELEMENTO. `@drains(head)` diz que um laço libera todos os elementos — e o
koichiro verifica isso: um laço que não libera nada é `CONTRACT_NOT_HONORED`, uma coleção que nada
esvazia é um `LEAK`, `free(cur); cur = cur->next;` é um `USE_AFTER_FREE`, liberar um cursor duas
vezes antes de ele avançar é um `DOUBLE_FREE`, e todo cursor fica pendente (dangling) quando a
coleção é esvaziada.

[`demo/list.c`](demo/list.c) é tudo isso em 30 linhas — construir, percorrer, esvaziar — e
verifica limpo:

```
$ koichiro demo/list.c
demo/list.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

A forma por TIPO alcança código que o koichiro não pode editar. A lista de clusters do ImageMagick é
percorrida em nove funções de `MagickCore/segment.c`; uma única linha só de comentário em uma
overlay incluída à força
([`demo/imagemagick/koichiro_magick_lists.h`](demo/imagemagick/koichiro_magick_lists.h)) leva esse
arquivo de 83 achados a 14, com todos os 54 `USE_AFTER_FREE` e os 4 `DOUBLE_FREE` eliminados. O
que um cabeçalho não pode dizer é qual laço esvazia a lista — isso é um fato sobre uma instrução
— então essas coleções continuam RED até que o esvaziamento seja declarado no laço. Essa é a
pergunta que o koichiro deve fazer, e não uma que ele possa responder de fora do arquivo.

*Medido em setembro de 2026 no ImageMagick 7.1.2-27 com o koichiro da época; versões posteriores do koichiro relatam totais diferentes.*

## Verificação de baixo nível configurada (`--safety`)

Algumas propriedades de código de baixo nível simplesmente não estão no código-fonte: quais
funções rodam em uma interrupção, o que uma API de dispositivo pode fazer, quanta pilha um build
usa, que memória um motor de DMA pode alcançar. `--safety=project.json` as obtém de um arquivo de
projeto e de arquivos de contrato, e verifica o código-fonte contra elas:

```sh
koichiro --format=json --safety=demo/safety/project.json
```

Um perfil pode proibir alocação no heap, bloqueio, espera e recursão, e o que sai do programa:
`network`, `process` (iniciar outro programa), `file_write` e `output`. As funções comuns da biblioteca C
são conhecidas; `fopen(path, "r")` não escreve nada, `fopen(path, mode)` não fica decidido e não passa.

| propriedade | documento |
|---|---|
| efeitos proibidos em um fecho de chamadas (alocação, bloqueio, espera, recursão), por bloco ou função | [efeitos](docs/configured_effects.md), [recursão](docs/configured_recursion.md), [efeitos por estado](docs/configured_state_effects.md) |
| máquinas de estado de recursos (ordem das operações, estados finais, resultados por valor de retorno) | [protocolos](docs/configured_protocols.md), [resultados](docs/configured_protocol_results.md), [blocos](docs/configured_protocol_blocks.md), [fronteiras de função](docs/configured_function_boundaries.md) |
| buffers emprestados por operações assíncronas (sem alteração, liberação ou reutilização antes da conclusão) | [empréstimos assíncronos](docs/configured_async_borrows.md), [capacidade](docs/configured_borrow_capacity.md), [alinhamento](docs/configured_borrow_alignment.md), [marcas de buffer](docs/configured_buffer_marks.md), [armazenamento somente leitura](docs/configured_storage_permissions.md) |
| contextos de execução (interrupção, thread) e as APIs que cada um permite | [contextos](docs/configured_contexts.md) |
| intervalo e alinhamento de leituras, escritas e acessos via API | [acesso no código-fonte](docs/configured_source_access.md), [capacidade da API](docs/configured_access_capacity.md), [alinhamento da API](docs/configured_access_alignment.md), [ponteiros retornados](docs/configured_return_pointer.md), [reatribuição de ponteiros](docs/configured_pointer_bindings.md) |
| laços e contadores em verificações ordenadas | [for](docs/configured_for_loops.md), [do-while](docs/configured_do_while.md), [atualizações sem sinal](docs/configured_unsigned_updates.md), [parâmetros inteiros](docs/configured_integer_parameters.md) |
| contratos de alocação, limites de pool e de heap, regiões de memória | [alocação](docs/configured_allocation.md), [regiões de memória](docs/configured_memory_regions.md) |
| profundidade de chamadas e uso de pilha (a partir da saída `-fstack-usage` do compilador) | [profundidade de chamadas](docs/configured_call_depth.md), [uso de pilha](docs/configured_stack_usage.md) |
| mapas de registradores MMIO (somente leitura / somente escrita, write-1-to-clear, read-to-clear, bits reservados, largura de acesso, barreiras exigidas) | [MMIO](docs/configured_mmio.md) |
| limites de tempo de execução fornecidos por uma ferramenta WCET externa, vinculados ao build | [tempo de execução](docs/configured_execution_time.md) |
| vinculação dos arquivos de contrato aos fontes, opções de compilação e alvo para os quais foram escritos | [artefatos](docs/configured_contract_artifacts.md), [compilação](docs/configured_contract_compilation.md), [alvo](docs/configured_contract_target.md) |

Toda obrigação é reportada como `verified`, `conditional` (vale sob contratos externos, que o
resultado lista como premissas), `unverified` ou `violation`. Tudo o que o koichiro não consegue
resolver é `unverified`, e a execução só passa quando toda obrigação é `verified`, ou
`conditional` sob premissas que o arquivo de projeto aceita explicitamente. Os documentos acima
estão em japonês, e cada um declara o que não cobre.
[`demo/safety/`](demo/safety/) e [`demo/dma/`](demo/dma/) são exemplos completos sobre
dispositivos fictícios.
[`demo/littlefs/`](demo/littlefs/README.md) mede a verificação de efeitos no littlefs contra o grafo de
chamadas do compilador: 2.774 veredictos, nenhum errado.
[`demo/freertos/`](demo/freertos/README.md) mede da mesma forma a verificação do contexto de execução no
núcleo do FreeRTOS — quais funções exportadas podem executar em uma interrupção: 5.412 veredictos,
nenhum errado.
[`contracts/c-library.contracts.json`](contracts/c-library.contracts.json) é um pacote de contratos para
as funções de string do C e os builtins do compilador, que um projeto pode adotar.

## O que um GREEN promete e o que não promete

Um GREEN significa: dentro das verificações que foram executadas, no código que o koichiro analisou,
todo caminho está em conformidade com os contratos declarados. Ele não significa:

- **Seguro além dos eixos que estavam ativos.** Um arquivo sem `@spatial` não teve nenhum limite
  verificado; onde `@koichiro` marca parte de um arquivo, o restante dele não teve nada verificado.
- **Seguro além dos contratos.** Um contrato sobre código que o koichiro não viu é aceito por
  confiança e é listado como a fronteira de confiança; `@unsafe` é a palavra do autor e também é
  listado. `verified` é a resposta sem nada aceito por confiança.
- **Seguro além do que o build define.** Código excluído pelo pré-processador, um
  `compile_commands.json` diferente ou um alvo diferente não foram analisados.

O que o koichiro não consegue modelar, ele recusa em vez de ignorar: `UNSTRUCTURED_GOTO` (gotos
para trás, saltos para rótulos aninhados, gotos computados), `LOOP_FIXPOINT_LIMIT`,
`UNSUPPORTED_CONSTRUCT`, e `unverified` sob `--safety`. Em código real grande, essas recusas
fazem parte do resultado — uma função que contém uma delas permanece RED até ser reestruturada ou
declarada.

Se você encontrar um GREEN que não deveria sê-lo, por favor reporte-o com uma reprodução mínima:
esse é o tipo mais grave de bug que o koichiro pode ter.

## Arquitetura

O motor de análise é desacoplado do front-end: ele trabalha sobre uma IR independente do
front-end, de modo que analisar C/C++ é uma peça substituível.

```
*.c / *.cpp  ──▶ libclang front-end  ┐
                 (src/frontend_c.nim) ├─▶ Program IR ─▶ typestate engine ─▶ diagnostics
*.mc         ──▶ mini-format parser  ┘   (src/ir.nim)   (src/analyze.nim)
                 (src/parse.nim)
```

| arquivo | papel |
|---|---|
| `src/ir.nim` | IR independente do front-end (`Program`: recursos + árvore de instruções) |
| `src/analyze.nim` | motor de typestate (origens, fusão may-set, ponto fixo de laços, varredura de vazamentos, cobertura) |
| `src/clang.nim` | FFI mínimo de libclang (structs por valor conformes ao ABI de C) |
| `src/frontend_c.nim`, `src/cfront_*.nim` | rebaixam C/C++ real e os comentários de anotação para `Program` |
| `src/annotations/` | registro do vocabulário de anotações |
| `src/compile_db.nim` | extrai as flags de análise de `compile_commands.json` |
| `src/safety_config.nim`, `src/safety_check.nim` | `--safety`: arquivos de projeto e de contrato, verificações configuradas |
| `src/effect_facts.nim`, `src/protocol_*.nim` | `--safety`: efeitos do fecho de chamadas, máquinas de estado e empréstimos |
| `src/parse.nim` | parser de mini-formato (fixtures do motor) |
| `src/koichiro.nim` | CLI: despacha por extensão, imprime os diagnósticos |

## Outras linguagens: o formato de intercâmbio de IR (experimental)

O motor não lê código-fonte: um front end rebaixa cada função para a representação intermediária
(IR) do koichiro, e o motor analisa isso. O front end de C/C++ é embutido. Um front end para
outra linguagem pode viver fora do koichiro e entregar suas funções como um arquivo JSON, que o
koichiro analisa como um arquivo C:

```sh
koichiro build/parser.koir.json
```

O formato é experimental (`schemaVersion` 0) e leva o que cada verificação do motor lê: a posse e o
fluxo de controle, e os fatos das verificações de limites, travas, inicialização, uniões
etiquetadas e referências, que a descrição nomeia quando os contém. Leva também as chamadas que cada função faz, pelo que
uma unidade descrita pode figurar entre os `sources` de um projeto `--safety` e ser verificada
junto com o código C que chama. O koichiro recusa uma descrição que não entende por
completo, e o front end escreve o que não conseguiu traduzir como uma operação `unsupported`,
que é reportada. Veja [docs/ir_interchange.md](docs/ir_interchange.md) (em inglês).

## Testes

`tests/*.mc` acionam o motor diretamente (17 casos), e `tests/ir/*.koir.json` o fazem pelo
formato de intercâmbio de IR (103 casos). `tests/c/*.c` e `tests/cpp/*.cpp` carregam
esses cenários mais as verificações específicas de anotações em C e C++ reais (435 casos); o
runner rebaixa cada um via libclang e verifica os diagnósticos produzidos — **incluindo a sua
linha de origem** — contra os marcadores `//EXPECT CODE` em cada arquivo (na própria linha, ou
`//EXPECT CODE@LINE`). Uma linha errada ou um diagnóstico faltante / excedente faz a suíte
falhar. `tests/run_tests_project.nim` verifica o resultado de cobertura em todo o projeto, as
suítes `tests/run_tests_*.py` verificam `--safety` de ponta a ponta, e
`demo/verify_three_state.py` verifica o [corpus de três estados](demo/README_three_state.md) e o
material do servidor MCP gerado a partir dele.

## Licença

O koichiro é distribuído sob a Licença Apache 2.0 ([LICENSE.md](LICENSE.md)). O material proveniente de
outros projetos e as respectivas licenças estão registrados em [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
