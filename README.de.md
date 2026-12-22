# koichiro

[English](README.md) · [简体中文](README.zh.md) · [日本語](README.ja.md) · [Español](README.es.md) · [Português](README.pt.md) · [Français](README.fr.md) · **Deutsch**

**koichiro prüft C- und C++-Code gegen die Speichersicherheitsregeln, die er deklariert.** Sie schreiben als Kommentare neben den Code, wem ein Puffer gehört, wer ihn freigibt und wie lange eine Ausleihe gilt; koichiro prüft statisch und auf jedem Pfad, dass der Code tut, was diese Kommentare sagen. Es ist kein Compiler und ändert Ihren Build nicht.

**Gebaut, um C/C++ mit KI-Agenten zu schreiben.** Über seinen [MCP-Server](#mit-ki-coding-agenten-mcp) prüft ein Agent das C/C++, das er gerade geschrieben hat, fragt, warum ein Befund auftritt und wie die Korrektur aussieht, und wiederholt das, bis die Prüfungen nichts mehr melden. Speichersicherheit wird so Teil der Schreibschleife des Agenten statt einer nachträglichen Review, und die Annotationen, die er schreibt, bleiben als Regeln im Code, die koichiro weiter prüft.

> Status: **v0.5.2**, frühe Entwicklungsphase. Die Schnittstellen, das Annotationsvokabular und
> die JSON-Ausgabe können sich noch ändern.
>
> Früher unter dem Namen **kenbi** (bis 0.3.4).

## Ein erster Blick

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

`@koichiro` stellt die Datei unter die Ownership-Prüfung, und `@mem` deklariert eine Ressourcenart und wie sie belegt und freigegeben wird. Ändern Sie das frühe Return zu `{ free(p); return NULL; }`, und die Datei meldet `ok — no findings from the checks that ran` mit Exit-Code 0. Die Zeile `checked:` gehört zu jedem Ergebnis: keine Befunde gilt nur für die dort aufgeführten Prüfungen.

Die Tabelle zählt jede Funktion für jede Prüfung: Die Prüfung lief auf ihr, die Funktion enthält nichts, was die Prüfung betrachtet, oder sie enthält etwas und die Prüfung lief nicht. `nothing left unchecked` ist der Anteil der Funktionen, die für jede Prüfung in den ersten beiden Gruppen liegen. Die Zahl zeigt, wie weit die Prüfungen reichten, entscheidet nicht über das Ergebnis, und eine gelaufene Prüfung kann trotzdem Befunde gemeldet haben.

## Was es unterscheidet

- **Deklariert, nicht abgeleitet.** koichiro rät nicht, was der Code bedeutet. Es prüft den Code gegen das, was die Annotationen deklarieren; ein Befund ist also eine Stelle, an der der Code von einer festgelegten Regel abweicht, kein Muster, das verdächtig aussieht.
- **Unbewiesen ist nicht grün.** Wo koichiro nicht zeigen kann, dass jeder Pfad die Regeln einhält, meldet es einen Befund, und was es nicht modellieren kann (etwa ein Rückwärts-`goto`), meldet es ebenfalls, statt es zu überspringen. Ein Ergebnis ohne Befunde ist die Aussage, für die koichiro einsteht.
- **Jeder Pfad, ohne den Code auszuführen.** Sanitizer und Tests sehen die Pfade, die laufen; koichiro folgt jedem Pfad durch Schleifen, frühe Returns, `goto`-Aufräumleitern und C++-Exceptions.
- **Deterministisch, mit angegebenem Umfang.** Dieselbe Eingabe ergibt dieselbe Ausgabe, und jedes Ergebnis nennt die ausgeführten Prüfungen, die Verträge, auf denen es beruht, und jedes `@unsafe`, das einen Befund unterdrückt hat.
- **Schrittweise einführbar.** Jede Prüfung wird einzeln aktiviert, pro Datei, Funktion oder Block, sodass bestehender Code nicht zu einer roten Wand wird.

## Mit KI-Coding-Agenten (MCP)

Der [MCP-Server](mcp/README.md) gibt einem Agenten den Prüfer und das Material, um danach zu handeln:

| | was der Agent bekommt |
|---|---|
| `check_memory_safety` | die Befunde von koichiro mit einer Zusammenfassung, die angibt, welche Prüfungen auf welchen Funktionen liefen, sodass „keine Befunde“ nie als „sicher“ gelesen wird |
| `explain_finding` | zu einem Befundcode oder einer CWE-Nummer: was ihn auslöst, warum eine halbe Korrektur weiter scheitert, und die Korrektur mit dem Vertrag, den sie deklariert |
| `check_configured_safety` | für Regeln, die keine Speichersicherheit sind (`// @verify(profile)`, `--safety`): ob eine Funktion und alles, was sie aufruft, frei von dem bleibt, was ihr Profil verbietet — Heap-Allokation, Rekursion, Blockieren — und worauf jedes Ergebnis beruht |
| `koichiro://annotations` | die Annotationsreferenz |
| `koichiro://patterns` | sichere C/C++-Formen, die koichiro akzeptiert, neben den unsicheren, die es ablehnt |

Die Schleife lautet schreiben → prüfen → erklären → korrigieren → erneut prüfen, und koichiro, nicht das Modell, entscheidet, wann sie fertig ist. Der Server weist den Agenten außerdem an, in Kommentaren nicht zu wiederholen, was eine Annotation bereits sagt: Die Annotation wird geprüft, ein Kommentar nicht.

Die Schleife an [`demo/quickstart.c`](demo/quickstart.c), mit den tatsächlichen Antworten des Servers (auf jede Zusammenfassung folgt das vollständige JSON-Dokument von koichiro, hier weggelassen):

1. Der Agent schreibt `dup_name` und ruft `check_memory_safety` auf:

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

2. Er ruft `explain_finding` mit `LEAK` auf und erhält ausgearbeitete Beispiele; das erste endet mit der Korrektur:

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

3. Er gibt `p` beim frühen Return frei (`if (p[0] == '\0') { free(p); return NULL; }`) und prüft erneut:

   ```text
   koichiro: no findings in 1 file(s) from the checks that ran. This is not a statement about anything outside the scope below.

   Scope — the result covers only this:
     - ownership, lifetime and null (`@koichiro`, or a file with no marker): checked in every function
     - NOT checked anywhere: bounds (`@spatial`); locks (`@threadsafe`); initialisation (`@initcheck`); tagged unions (`@typecheck`); references into managed storage (`@refcheck`)
     - all 1 function(s): every check either ran or had nothing to look at
     - verified (nothing taken on trust): 1 of 1 adopted memory-relevant functions
     - code the preprocessor excluded under these flags was not analysed
   ```

[`integrations/agent/`](integrations/agent/) enthält passende Anweisungen für Claude Code (`koichiro/SKILL.md`), Codex-artige Agenten (`AGENTS.md`) und GitHub Copilot.

Die Einrichtung steht in [`mcp/README.md`](mcp/README.md#configure-in-an-mcp-client).

## Was geprüft wird

Jede Prüfung wird einzeln aktiviert:

| Achse | Opt-in | was geprüft wird |
|---|---|---|
| Besitz / Lebensdauer | `@koichiro` (oder eine Datei ohne Marker) | Use-after-Free, Double-Free, Lecks an jedem Ausgang, Use-after-Move, falscher Deallocator, hängende Rückgaben, Borrow- und Arena-Lebensdauern, deklarierte Verträge gegen Funktionsrümpfe, C++-RAII-Eigentümer, Smart Pointer und Exception-Pfade |
| Null | immer, mit `@nullable` / `@nonnull` | Dereferenzierung eines möglicherweise oder bekanntermaßen nullen Zeigers, mit flusssensitiver Verengung |
| Grenzen | `@spatial` | ein nicht vertrauenswürdiger Index oder eine Größe, die einen Puffer erreicht, benötigt eine vorhandene, ausreichende, überlaufsichere Grenzprüfung; `@counted_by` und deklarierte Datenstruktur-Invarianten (`@invariant` / `@maintains`) |
| Initialisierung | `@initcheck` | eine lokale Variable, die gelesen wird, bevor sie auf jedem Pfad zugewiesen wurde |
| getaggte Unions | `@typecheck` + `@variant` | ein Union-Member, der verwendet wird, wo sein Tag nicht bewiesen ist |
| Referenzen | `@refcheck` + `@invalidates` / `@preserves` | ein Zeiger, eine Referenz oder ein Iterator in einen Puffer oder Container, verwendet nach einem Aufruf, der ihn neu allokiert oder freigegeben haben kann |
| Referenzzählung | `@refcounted` am Typ | jeder genommene Anteil wird genau einmal zurückgegeben, nach dem letzten wird nichts mehr benutzt, gespeicherte Zeiger behalten ihren, und die Retain- / Release-Funktionen tun, was die Deklaration sagt |
| Locks | `@threadsafe` | ungeschützter Zugriff, unausgeglichene Locks, deklarierte Lock-Reihenfolge (AB-BA-Deadlock) |
| Low-Level-Eigenschaften | `--safety=project.json` | verbotene Effekte in einer Aufrufhülle, Zustandsautomaten für Ressourcen, Stack- und Aufruftiefe, Speicherregionen, MMIO und mehr – siehe [Konfigurierte Low-Level-Verifikation](#konfigurierte-low-level-verifikation---safety) |

Ein Marker über einer Funktion gilt für diese Funktion; einer, unter dem innerhalb weniger Zeilen
keine Funktion folgt, gilt für die ganze Datei. Um die ganze Datei abzudecken, egal wo der Marker
steht, `file` anhängen: `// @koichiro file`, `// @spatial file`, `// @refcheck file`.

Ein libclang-Frontend überführt echtes C / C++ (liest `compile_commands.json`) in eine
Typestate-Engine. Schleifen werden bis zu einem beschränkten Fixpunkt analysiert,
vorwärtsgerichtete `goto`-Aufräumleitern, `break` / `continue` und `try` / `catch` werden
modelliert, und was koichiro nicht modellieren kann, wird gemeldet statt übersprungen. Die Ausgabe
ist Text oder `--format=json`.

## Schnellstart

Mit einem fertigen Binary — für Linux (x86-64), macOS (Apple Silicon) oder Windows (x86-64), von der
[Release-Seite](https://github.com/puffball1567/koichiro/releases):

```sh
# Debian / Ubuntu; for other systems see "libclang je Betriebssystem installieren" below.
sudo apt-get install libclang1-14 libclang-common-14-dev
tar xzf koichiro-<version>-linux-x86_64.tar.gz
./koichiro-<version>-linux-x86_64/koichiro --version      # prints the libclang it found
./koichiro-<version>-linux-x86_64/koichiro path/to/file.c
```

Das Archiv enthält das Programm `koichiro`, das Vertragspaket für die C-Bibliothek und die Lizenzen;
es kann an beliebiger Stelle liegen. libclang ist nicht enthalten — koichiro verwendet die des Systems.

Das Linux-Binary benötigt glibc 2.35 oder neuer (Ubuntu 22.04, Debian 12). Für ältere Systeme, für
macOS auf Intel und für Linux auf arm64 gibt es kein fertiges Binary: bitte aus dem Quelltext bauen.
Die Binaries werden mit libclang 14 bis 20 unter Linux, Homebrews LLVM 18 unter macOS und LLVM 20
unter Windows getestet; die libclang von Xcode und seinen Command Line Tools gehört zu den
durchsuchten Orten, ist aber nicht Teil dieser Tests.

Aus dem Quelltext:

```sh
# Nim 2.2 or later: https://nim-lang.org/install.html
sudo apt-get install libclang1-14 libclang-common-14-dev
git clone https://github.com/puffball1567/koichiro
cd koichiro
nimble build -d:release
./koichiro demo/quickstart.c
```

## Voraussetzungen

- **libclang** 14 bis 20: nur die gemeinsame Bibliothek (`.so` / `.dylib` / `.dll`), die beim Start
  von koichiro geladen wird. Die `clang-c`-Header werden nicht gebraucht.
- **die eingebauten Header von clang** (`stddef.h`, `stdarg.h`, …), die libclang braucht, um eine
  Datei zu parsen, die einen davon einbindet. Die meisten clang/LLVM-Pakete liefern sie mit der
  Bibliothek; unter Debian und Ubuntu sind sie das eigene Paket `libclang-common-N-dev`.
- **Nim** >= 2.2 ([Installation](https://nim-lang.org/install.html)), nur zum Bauen aus dem
  Quelltext.

### Welche libclang geladen wird

koichiro sucht libclang unter den Namen und an den Orten, die die Pakete des Systems verwenden:
`libclang.so` und `libclang-13..20.so` unter Linux; Homebrews LLVM, die Xcode Command Line Tools und
Xcode unter macOS; den `PATH` und `C:\Program Files\LLVM\bin` unter Windows. Um selbst eine zu
benennen, wird `KOICHIRO_LIBCLANG` auf den Pfad der Bibliothek gesetzt:

```sh
KOICHIRO_LIBCLANG=/usr/lib/llvm-18/lib/libclang.so.1 koichiro file.c
```

`koichiro --version` gibt die geladene libclang aus; lässt sich keine laden, nennt koichiro, was es
versucht hat, und endet. Die eingebauten Header stammen aus dem Verzeichnis `lib/clang/<version>`
neben der geladenen Bibliothek, sofern die Compile-Zeile kein eigenes `-resource-dir` hat.
(`-d:koichiroLibclang=...` beim Bauen legt weiterhin die Vorgabe eines Builds fest.)

## Bauen und Testen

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

### libclang je Betriebssystem installieren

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

**macOS** (Homebrew-LLVM oder die Xcode Command Line Tools)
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

## Verwendung

```
koichiro [--format=text|json|sarif] [--compile-commands=PATH] [--project[=PATH]]
      [--baseline=PATH | --write-baseline=PATH] [--emit-contracts]
      <file> [more...] [-- <extra clang args>]
koichiro [--format=text|json] --safety=project.json
koichiro --version
```

- `koichiro --version` gibt die Version von koichiro und die geladene libclang aus.
- `*.c *.cc *.cpp *.cxx` → libclang-Frontend (C oder C++ anhand der Endung).
- `*.mc` → Mini-Format.
- Für C/C++ stammen die Parse-Flags aus `compile_commands.json`: per
  `--compile-commands=PATH` übergeben, oder sie wird durch Aufwärtssuche von der
  Quelldatei automatisch gefunden. Alles nach `--` wird an die clang-Kommandozeile
  angehängt.
- Das Erzeugen von `compile_commands.json` kann Code des Projekts ausführen: Der
  Konfigurationsschritt von CMake führt dessen `CMakeLists.txt` aus, und ein Werkzeug, das einen
  Build aufzeichnet, führt diesen Build aus. Bei nicht vertrauenswürdigem Code erzeugen Sie die
  Datei in einer isolierten Umgebung, oder übergeben Sie die Quelldateien direkt, mit den nötigen
  Flags nach `--`. Auch dann wird eine Datenbank in einem übergeordneten Verzeichnis verwendet;
  mit `--compile-commands=/dev/null` wird keine benutzt. Siehe [SECURITY.md](SECURITY.md).
- `--project[=compile_commands.json]` analysiert jede Übersetzungseinheit, die die Datenbank
  auflistet. Die Befunde jeder Datei bleiben ihre eigenen (Annotationen gelten pro Datei, ebenso
  die Analyse) — was hinzukommt, ist die **Hülle**: ein vertraglich deklarierter Aufruf einer
  Funktion, die in einer anderen analysierten Einheit definiert ist, wird zum Urteil dieser Einheit
  aufgelöst, sodass ein GREEN, dessen gesamte Abhängigkeitshülle analysiert und GREEN ist, als
  *verified* gilt, und die vertrauenswürdige Grenze schrumpft auf das, was nichts im Projekt
  definiert (eine als Binärdatei ausgelieferte Bibliothek, das Betriebssystem, eine FFI-Kante).
  Ohne Pfad wird die Datenbank durch Aufwärtssuche von der ersten angegebenen Datei gefunden.
- `--format=json` gibt maschinenlesbare Befunde mit stabilen Codes aus (für CI,
  Editoren und Agenten); `--format=text` (Standard) ist menschenlesbar.
- `--format=sarif` schreibt die Befunde als SARIF-2.1.0-Log, das Format, das GitHub Code Scanning
  und andere Dienste lesen. Jeder Befund trägt einen Fingerabdruck, der nicht von seiner Zeile
  abhängt, sodass eine Warnung verfolgt wird, wenn sich der Code um sie herum verschiebt.
- `--write-baseline=PATH` hält die Befunde eines Laufs fest (und endet mit `0`); `--baseline=PATH`
  meldet danach nur die Befunde, die nicht in dieser Aufzeichnung stehen, und nur sie bestimmen
  den Exit-Code. Aufgezeichnete Befunde bleiben Befunde — die Ausgabe zählt sie und sagt das —,
  stehen aber nicht im Weg, während koichiro oder eine neue Prüfung in Code eingeführt wird, der
  bereits welche hat. Abgeglichen wird nach Datei, Code und Meldung, nicht nach Zeile. In JSON
  erhält jeder Befund `baseline: "new" | "known"`, in SARIF `baselineState`.
- `--safety=project.json` führt die konfigurierten Low-Level-Prüfungen aus, die unter
  [Konfigurierte Low-Level-Verifikation](#konfigurierte-low-level-verifikation---safety) beschrieben sind.
- Exit-Code: `0` sauber · `1` Probleme gefunden · `2` Nutzungs- / Parse-Fehler.

### In der CI

Den Ausgangspunkt einmal aufzeichnen und einchecken; danach scheitert jeder Lauf nur an Neuem:

```yaml
- run: koichiro --format=sarif --baseline=koichiro-baseline.json --project > koichiro.sarif
- uses: github/codeql-action/upload-sarif@v3
  if: always()
  with:
    sarif_file: koichiro.sarif
```

`koichiro --write-baseline=koichiro-baseline.json --project` erneut ausführen, sobald Befunde behoben
sind, damit die Aufzeichnung mit ihnen schrumpft.


## Opt-in: Datei, Funktion oder Block

`@koichiro` markiert, was unter Disziplin steht — Befunde außerhalb davon werden verworfen, sodass
die Einführung schrittweise erfolgt und nie eine rote Wand entsteht. Der Marker bindet an das,
worüber er steht:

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

Ein Block unter Disziplin stellt seine Funktion **nicht** darunter: Solche Blöcke werden gezählt
und in einer eigenen Zeile gemeldet (`blocks adopted`), nie in die Zahl der übernommenen
Funktionen eingerechnet.

## Verträge für eine Bibliothek ausliefern

Ein Vertrags-Overlay ist eine Datei aus Kommentaren — es kann neben einer Bibliothek
veröffentlicht oder von einem Nutzer für eine Bibliothek geschrieben werden, die nie von koichiro
gehört hat. In beiden Fällen muss der Empfänger wissen, was es beschreibt, also sagt das Overlay
es, und koichiro prüft, was es prüfen kann:

```c
// @contracts_for ImageMagick { version: 7.1.2-27, requires: MAGICKCORE_QUANTUM_DEPTH=16 }
// @allocator magick::mem { alloc: AcquireQuantumMemory, free_returns_null: RelinquishMagickMemory }
// @contract qsort { borrows: $1 }
```

- `requires:` wird gegen die Kompilierzeile **geprüft**. Ein Build, der einer Bedingung
  widerspricht, ist ein Fehler (`CONTRACT_PACKAGE_MISMATCH`) — diese Verträge wurden für einen
  anderen Build geschrieben, also gilt möglicherweise nicht, was sie versprechen. Eine Bedingung,
  die die Kompilierzeile nicht entscheidet, wird als *unverifiziert* gemeldet, nie als erfüllt.
- `version:` wird als **deklariert** mitgeführt. koichiro kann die Version einer Bibliothek nicht aus
  dem Quelltext lesen und gibt das auch nicht vor; der Bericht sagt „version declared, not verified".

`--format=json` trägt das Ganze (`contractPackages` mit `versionDeclared`, `requires`,
`mismatched`, `unverified`, `appliesToThisBuild`), sodass ein Nutzer entscheiden kann, ob er
einem Vertragssatz vertraut, bevor er sich darauf verlässt.

### Einen Vertragssatz veröffentlichen

`--emit-contracts` gibt die Vertrags-*Oberfläche* dessen aus, was analysiert wurde, statt es zu
prüfen — die Form, die eine Bibliothek ausliefert, damit ein anderes Werkzeug (ein anderer
Prüfer, ein Binding-Generator, das Frontend einer anderen Sprache) Aufrufer an die Verträge der
Bibliothek binden kann, ohne deren Kommentare erneut zu lesen:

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

`resources` ist das Vokabular alloc → free: Ein Nutzer, dem nur die Deallocatoren genannt
werden, kann nicht erkennen, welcher Aufruf ihm die Verpflichtung überhaupt übergeben hat. Und
jeder Vertrag trägt den `status`, den dieser Lauf für die dahinterstehende Implementierung
festgestellt hat, denn „ein Vertrag ist deklariert" darf nicht als „die Implementierung wurde
geprüft" lesbar sein:

| `status` | was der Lauf festgestellt hat |
|---|---|
| `declared` | keine Implementierung hier (ein Prototyp oder ein von außen geschriebener Vertrag) — **nichts wurde verifiziert** |
| `unchecked` | der Rumpf ist vorhanden, steht aber nicht unter `@koichiro`: koichiro hat ihn nicht geprüft |
| `red` | der Rumpf steht unter `@koichiro` und widerspricht seinen Verträgen — verlassen Sie sich nicht darauf |
| `green` | geprüft und sauber, gestützt auf Vertrauen (ein nicht abgedeckter vertraglich deklarierter Callee oder ein `@unsafe`) |
| `verified` | geprüft und sauber, ebenso seine gesamte vertragliche Hülle: kein Rest |

Veröffentlichen ist keine Prüfung: Das Dokument wird ausgegeben, und der Exit-Code ist 0, selbst
wenn der Code Befunde hat. Diese erhalten Sie mit einem gewöhnlichen `koichiro`-Lauf.

## „GREEN" und „verified" sind unterschiedliche Antworten

Eine Annotation ist kein Beweis, und das Abdeckungsergebnis sagt das:

| | was es bedeutet |
|---|---|
| `GREEN (contracted)` | die Grenzen sind deklariert — sicher *unter der Voraussetzung* der Verträge, auf denen es beruht |
| `verified` | auch seine gesamte vertragliche Abhängigkeitshülle ist abgedeckt: nichts wird auf Vertrauen angenommen |
| `trusted frontier` | die nicht abgedeckten Callees, auf denen ein GREEN derzeit beruht — decken Sie diese ab, um sie zu schließen |
| `@unsafe vouches` | die Stellen, an denen der Autor zugesichert hat, was koichiro nicht prüfen konnte, jeweils mit dem Code des unterdrückten Befunds |

`verified` ist eine echte Teilmenge von `GREEN`. Einen Vertrag auf einem nicht abgedeckten Callee
zu deklarieren, verschiebt eine Funktion von RED nach GREEN und setzt diesen Callee auf die
vertrauenswürdige Grenze; ein `@unsafe`, das tatsächlich einen Befund unterdrückt, hält die
Funktion GREEN und dauerhaft außerhalb von `verified`, mit benannter Stelle. Eine Operation, die
koichiro nicht verifizieren kann, kann also nie als verifiziert erscheinen, weil jemand sie annotiert
hat. All dies steht in `--format=json` (`green`, `verified`, `trustedFrontier`,
`unsafeVouches` und pro Einstiegspunkt `flows` mit ihren `blockers`).

```sh
koichiro --compile-commands=build/compile_commands.json src/img.c
koichiro --project=build/compile_commands.json          # the whole project, one closure
koichiro --emit-contracts src/*.c                       # publish the contract set instead
koichiro --format=json src/*.c
koichiro foo.cpp -- -Iinclude -DDEBUG
```

Das JSON-Dokument ist `{ "version", "tool", "findings": [ { "file", "line",
"code", "severity", "message" } ], "coverage", "scope" }`; die Codes sind stabil und die Reihenfolge
ist deterministisch. Lese-/Parse-Fehler erscheinen als `PARSE_ERROR`-Befunde.
`scope` gibt für jede analysierte Datei an, welche Prüfungen auf welchen Funktionen liefen: für jede von
`ownership`, `bounds`, `locks`, `initialisation` und `taggedUnions` einen `mode`, der `file` (alle Funktionen),
`functions` (einige; die übrigen stehen in `unchecked`) oder `off` ist, dazu die mit `@koichiro` übernommenen Blöcke
in sonst nicht geprüften Funktionen. Eine Datei ohne Befunde ist nur innerhalb dieses Umfangs sauber; die
Textausgabe zeigt ihn unter jeder Datei an.

## Annotationen

Ressourcen werden in Kommentaren deklariert und über einen projektweit eindeutigen,
bereichsqualifizierten Namen referenziert. Die Verpflichtung haftet an der
*Allokation* (ihrem „Ursprung"), nicht an der Variable: Kopien aliasieren sie,
innere Zeiger leiten sich davon ab, und ein `free` / move löst sie ein. Verzweigungen
werden solide zusammengeführt (ein Zustand ist nach einer Vereinigung möglich, wenn
er auf *einem der beiden* Pfade möglich ist — ein `free` auf nur einem Pfad lässt
also auf dem anderen ein Leck zurück).

```c
/* @mem demo::buf { size: n, free: free, owner: p } */
char *p = malloc(n);     // alloc of demo::buf (p is the owner)
char *r = p + 16;        // interior pointer — inferred, must not be freed
consume(p);              // use
sink(p);  // @move demo::buf   — obligation transferred out; p is now moved-from
```

- **Allokation**: eine Initialisierung / Zuweisung, deren rechte Seite aus der
  `malloc`-Familie oder ein C++-`new` ist, bindet die Verpflichtung an die Zielvariable.
- **Freigabe**: `free(p)` oder C++-`delete`/`delete[] p`.
- **innerer Zeiger**: `p + off` leitet einen inneren Zeiger in denselben Ursprung ab.
- **Alias**: `q = p` macht `q` zum Alias des Ursprungs von `p`.
- **copy**: `// @copy <resource>` an einer Zuweisung markiert eine *tiefe* Kopie —
  ein neues, unabhängiges besessenes Objekt mit eigener Verpflichtung, kein bloßer
  Alias.
- **move**: ein Aufruf in einer Zeile mit `// @move` überträgt die Verpflichtung.
  Bei einer Zuweisung oder Initialisierung (`y = x;  // @move`) übernimmt das Ziel das Objekt und
  der Name `x` ist aufgegeben: Ihn danach zu verwenden ist `USE_AFTER_MOVE`.
- **unsafe**: `// @unsafe` an einer Zeile stellt sie unter Quarantäne — Befunde
  dort werden unterdrückt (Sie übernehmen die Verantwortung). Ein `@unsafe`, das
  nichts abdeckt, wird als `STALE_UNSAFE` gemeldet, wie ein ungenutztes
  Lint-Disable.
- **Null-Sicherheit**: `// @nullable` (oder `@nonnull`) an einer Deklaration
  markiert, ob ein Zeiger null sein darf; das Dereferenzieren eines nullable-Zeigers
  ohne Null-Prüfung (`if (p)`, `if (p != NULL)`, frühes `return`) ist `NULL_DEREF` —
  die `Option<T>`-Disziplin, flusssensitiv mit Verzweigungsverengung.
- **frees-Vertrag**: `// @frees(param)` über einer Funktion deklariert, dass sie
  dieses Argument freigibt. Aufrufstellen behandeln den Aufruf dann als Freigabe
  (er komponiert also mit Double-Free / Leck), und der eigene Funktionsrumpf wird
  geprüft — gibt er den Parameter nicht tatsächlich frei, ist das
  `CONTRACT_NOT_HONORED` (deklarierte Absicht vs. Implementierung, was ein Werkzeug
  ohne Annotationen nicht prüfen kann).
- **must-use-Rückgabe**: `// @must_use` über einer Funktion deklariert, dass ihr
  Ergebnis verbraucht werden muss; ein Aufruf, dessen Wert verworfen wird (eine
  bloße Anweisung, nicht zugewiesen / zurückgegeben / übergeben / getestet) ist
  `UNUSED_MUST_USE` — die `#[must_use]`-Disziplin für ignorierte Fehlercodes und
  geleckte Allokationen.
- **exklusiver Parameter**: `// @unique(param)` über einer Funktion deklariert, dass während
  eines Aufrufs kein anderes Argument das Objekt erreicht, in das `param` zeigt (was `restrict`
  in C verspricht und kein Compiler prüft). An jedem Aufruf wird das Argument mit jedem anderen
  Zeigerargument verglichen: dasselbe Objekt ist `UNIQUE_ALIASED`, ein Paar, dessen
  Verschiedenheit nichts zeigt, ist `UNIQUE_UNPROVEN`. Verschiedene Variablen, verschiedene
  Member einer Struktur, getrennte Allokationen im Aufrufer und ein Parameter, den der Aufrufer
  selbst als `@unique` deklariert, gelten als verschieden. Im Rumpf ist das Speichern des
  Zeigers oder einer Kopie an einem Ort, der den Aufruf überdauert, `UNIQUE_ESCAPES`.
- **nach dem Aufruf zurückgegeben**: `@borrows(param)` und `@unique(param)` versprechen beide, dass
  nach der Rückkehr des Aufrufs niemand den Zeiger mehr hält, und der Rumpf wird darauf geprüft.
  Das Speichern des Zeigers oder einer Kopie in einer globalen Variable, einem Feld oder über
  einen anderen Zeiger ist `BORROW_ESCAPES` / `UNIQUE_ESCAPES`; ebenso die Übergabe an eine
  Funktion, deren Parameter nicht dasselbe verspricht (`@borrows` oder `@unique`, wiederum im
  Rumpf jener Funktion geprüft). Die lesenden und schreibenden Funktionen der C-Bibliothek
  (`memcpy`, `strlen`, `printf`, …) und deklarierte Freigabefunktionen sind bekannt.

### Goto-Vokabular (optional — die strukturierte Absicht eines goto deklarieren)

Häufige Vorwärts-Gotos werden automatisch modelliert (ohne Annotation): eine
vorwärtsgerichtete Aufräumleiter (`if(!p) goto fail; … fail: free()`) wird per
Join-Merge analysiert, und ein Vorwärts-Goto aus einer Schleife / einem Switch zu
einem Aufräum-Label wird zugelassen. Ein *rückwärtsgerichtetes* Goto-Loop, ein
Sprung zu einem verschachtelten Label oder ein berechnetes Goto bleibt abgelehnt
(`UNSTRUCTURED_GOTO`) — solide durch Ablehnung. Das optionale Vokabular lässt Sie
die strukturierte Bedeutung eines goto deklarieren, sodass koichiro es modelliert und
die Form gegenprüft:

- `// @goto_noreturn` an einem Label markiert einen nicht zurückkehrenden Endpunkt
  (abort / exit / longjmp): ein Pfad, der ihn erreicht, terminiert, sodass seine
  noch besessenen Verpflichtungen eingelöst werden — ein Abbruchpfad ist kein Leck
  (unterdrückt falsche Lecks auf Fehler-Abbruch-Pfaden).
- `// @goto_finally` an einem Label markiert den Aufräum-Konvergenztrichter.
  Opt-in-Einzeltrichter-Disziplin: ein Ausgang, der noch eine Ressource besitzt
  und *nicht* durch den Trichter geleitet wird, ist `FINALLY_BYPASSED`
  (`goto <funnel>`, damit die Freigabe dort geschieht). Die Vollständigkeit der
  Zusammenführung an der Konvergenz ist die übliche inferierte Analyse.
- `// @goto_backward` an einem goto deklariert es als Schleifen-Rückkante: ein
  einfaches Goto-Loop wird in ein do-while umstrukturiert und durch den
  beschränkten Fixpunkt analysiert (sodass iterationsübergreifende Gefahren
  erkannt werden), statt abgelehnt zu werden.

### Grenzen (`@spatial`)

`// @spatial` über einer Funktion oder auf Dateiebene schaltet die Grenzen-Achse für diesen
Bereich ein. Ein nicht vertrauenswürdiger skalarer Parameter, der einen Puffer indiziert oder die
Größe eines Schreibvorgangs wie `memcpy` bestimmt, muss eine auf dem Pfad vorhandene
Grenzprüfung haben — einen `if`-Guard, eine Schleifenbedingung, `% n`, ein Clamping oder eine
Maske —, sonst ist es `UNVALIDATED_INDEX` / `UNVALIDATED_SIZE`. Die Prüfung muss den Puffer
abdecken (`INAPPROPRIATE_BOUND`, wenn sie vorhanden, aber zu locker ist), ein vorzeichenbehafteter
Index braucht zusätzlich `i >= 0` (`INDEX_MAYBE_NEGATIVE`), und die Arithmetik des Guards darf
nicht überlaufen: `i + 4 <= n` bei einem vorzeichenlosen `i` wird nicht angerechnet;
`n >= 4 && i <= n - 4` schon. koichiro sucht die Prüfung auf dem Pfad; es entfernt nie eine.

koichiro liest einen Index oder eine Länge als Variable plus oder minus eine Konstante (`buf[i]`,
`buf[i + 1]`, `buf[i++]`, `*(p + i)`), als Konstante oder als `x % K` / `x & K`. Alles andere – ein
Produkt, ein Aufruf, zwei Variablen, ein verschachtelter Lesezugriff – lässt sich keiner Prüfung
zuordnen und wird gemeldet: Legen Sie den Wert in einer Variablen ab und begrenzen Sie diese. Auch
ein konstanter Index oder eine konstante Länge wird gegen die Puffergröße geprüft: Bei einem
Puffer variabler Größe (`buf[0]` auf `malloc(n * …)`) muss gezeigt sein, dass die Größe ausreicht,
durch eine Prüfung auf dem Pfad (`if (n >= 1)`) oder ein deklariertes `@invariant(n >= 1)`.

- `// @counted_by(<buf>: <len>)` über einer Funktion gibt einem Zeigerparameter seine Größe, auch
  als Feld (`b->buf: b->cap`) oder als Ringpuffer-Maske (`b->mask + 1`).
- `// @invariant(<field> <rel> <size>)` deklariert eine Datenstruktur-Invariante (zum Beispiel
  `parser->toknext <= num_tokens`). Das Feld ist dann geschützt: Jeder Schreibzugriff darauf
  braucht `// @maintains(...)`, was koichiro verifiziert (`UNGUARDED_INVARIANT_WRITE`,
  `INVARIANT_NOT_MAINTAINED`), und ein durch das Feld begrenzter Index ist über die Relation
  abgedeckt.
- `// @invariant(<param> >= <K>)` oder `// @invariant(<param> <rel> <param>)` über einer
  Funktion deklariert, was ihr Rumpf von ihren Parametern voraussetzt (`@invariant(n >= 2)`,
  `@invariant(next <= num)`). koichiro prüft das an jedem Aufruf in `@spatial`-Code: Für die
  Argumente muss gezeigt sein, dass sie es erfüllen – durch eine Prüfung auf dem Pfad, durch
  Konstanten oder durch die deklarierte Invariante des Aufrufers –, sonst ist der Aufruf
  `INVARIANT_NOT_MAINTAINED`.

### Referenzen in verwalteten Speicher (`@refcheck`)

- `// @refcheck` über einer Funktion oder auf Dateiebene: Eine lokale Variable, die einen Zeiger,
  eine Referenz, einen Iterator oder eine Sicht in Speicher hält, den ein anderes Objekt verwaltet
  (`p = buf->data`, `&v[0]`, `v.begin()`, `s.c_str()`), wird auf jedem Pfad verfolgt. Ihre
  Verwendung nach einem Aufruf, der diesen Speicher neu allokiert oder freigegeben haben kann, ist
  `REF_INVALIDATED`, wenn der Aufruf dies deklariert oder bekanntermaßen tut (`realloc`, `free`,
  die Methoden der Standardcontainer), und `REF_UNPROVEN`, wenn der Aufruf einen schreibbaren
  Zeiger oder eine Referenz auf das Objekt erhält und nichts deklariert. Den Zeiger nach dem
  Aufruf neu holen.
- Was verfolgt wird: Zeiger-, Referenz- und Iteratorvariablen; ein Struktur- oder Klassenwert mit
  einem Zeiger-Member (ein Slice, ein Cursor — das Ergebnis einer Funktion oder eine Kopie davon); Sichten (`string_view`, `span`),
  auch wenn sie aus ihren Teilen gebaut werden; ein Zeiger in einem Member einer lokalen Struktur
  oder in einem lokalen Array (jeder Member und jedes Element für sich; ein Element, das über einen
  nicht konstanten Index erreicht wird, kann jedes davon sein); und
  Closures — ein Lambda hält eine Kopie dessen, was es per Wert erfasst, liest das per Referenz
  Erfasste, wenn sein Rumpf läuft, und sein Rumpf wird überall dort gelesen, wo die Closure
  verwendet wird.
- `// @invalidates(...)` über einer Funktion deklariert, was sie neu allokieren oder freigeben kann:
  Parameter (`this` für eine Methode) und globale Variablen mit Namen, mit leeren Klammern, wenn
  nichts (`invalidates:` in einem `@contract`-Block für eine Bibliothek). Die Deklaration ist
  vollständig — die Funktion tut das mit nichts anderem —, und ihr Rumpf wird dagegen geprüft:
  etwas freizugeben oder neu zu allokieren, das sie nicht nennt, oder eine Funktion aufzurufen,
  die das kann, ist `REF_NOT_PRESERVED`. `// @preserves(param)` sagt dasselbe über einen
  Parameter. Eine Funktion des Programms, die nichts deklariert, kann jeden Speicher hinter einem
  Zeiger neu allokieren, ob er ihr übergeben wird oder nicht (über eine globale Variable oder
  einen anderen Zeiger auf dasselbe Objekt); ein über ihren Aufruf hinweg gehaltener Zeiger ist
  `REF_UNPROVEN`. Ein `const`-Parameter ist kein Versprechen. Die Funktionen der C-Bibliothek
  sind bekannt.
- Ein Objekt, das neu allokiert wird, kann dasjenige sein, in das ein anderer Zeiger zeigt: In
  `f(struct Buf *a, struct Buf *b)` ist ein Zeiger in `a` über einen Aufruf hinweg, der `b` neu
  allokiert, nicht sicher, ebenso wenig über einen, der neu allokiert, worauf eine globale
  Variable zeigt. `// @distinct(a, b)` über der Funktion deklariert die genannten Parameter und
  globalen Variablen als verschiedene Objekte, und jeder Aufruf wird geprüft: dasselbe Objekt für
  zwei davon ist `DISTINCT_ALIASED`, ein Paar, bei dem nichts die Verschiedenheit zeigt, ist
  `DISTINCT_UNPROVEN`. Speicher, der allein der Funktion gehört — ein lokales Array, ein lokaler
  Container —, ist für keine aufgerufene Funktion erreichbar.
- `// @returns_into(param)` über einer Funktion deklariert, dass ihr Ergebnis in Speicher zeigt, der
  über `param` erreichbar ist; die Kopie des Aufrufers wird dann wie ein aus dem Objekt gelesener
  Zeiger verfolgt (`// @returns_into()`: in keines ihrer Argumente; `returns_into:` in einem
  `@contract`-Block). Eine Funktion, die einen solchen Zeiger zurückgibt, ohne es zu deklarieren,
  ist `REF_RETURN_UNDECLARED`. Das Ergebnis einer Funktion, die nichts deklariert, kann in das
  zeigen, was irgendein Zeigerargument hält: seine Verwendung, nachdem dieses Argument ungültig
  wurde, ist `REF_UNPROVEN`. Von `strchr`, `memcpy` und ähnlichen ist bekannt, dass sie einen
  Zeiger in den Block ihres Arguments zurückgeben.

### Referenzzählung (`@refcounted`)

Wie Speicher verwaltet wird, entscheidet das Programm; koichiro prüft, ob die gewählte Disziplin
eingehalten wird. Ein Typ, dessen Objekte durch Referenzzählung geteilt werden, wird einmal
neben dem Typ deklariert:

```c
// @refcounted Buf { count: refs, retain: buf_retain, release: buf_release }
typedef struct Buf { int refs; int len; } Buf;

// @owns
Buf *buf_new(int len);          /* der Aufrufer erhält einen Anteil */
void buf_retain(Buf *b);        /* nimmt einen weiteren */
// @frees(b)
void buf_release(Buf *b);       /* gibt einen zurück; gibt bei null frei */
```

Jeder Halter eines Zeigers besitzt einen *Anteil*. koichiro verfolgt auf jedem Pfad jeder Funktion
die Anteile, die diese Funktion hält:

- Ein Anteil wird durch die Retain-Funktion genommen, durch das Empfangen des Ergebnisses einer
  `@owns`-Funktion oder durch die Ankunft in einem als `@frees` / `@moves` deklarierten
  Parameter. Er wird abgegeben durch die Release-Funktion, durch das Speichern des Zeigers (der
  Ort hält dann den Anteil), durch die Übergabe an einen `@frees`- / `@moves`-Parameter oder
  durch die Rückgabe aus einer `@owns`-Funktion. Jeder andere Parameter ist geliehen: Der
  Anteil des Aufrufers hält das Objekt für die Dauer des Aufrufs am Leben.
- Einen Anteil abzugeben, den die Funktion nicht hält, ist `COUNT_OVER_RELEASE`
  (`COUNT_NO_SHARE`, wenn er gespeichert, übergeben oder zurückgegeben wird); ein beim
  Verlassen noch gehaltener ist `COUNT_LEAK`; das Objekt zu benutzen, wenn nichts Bekanntes es
  am Leben hält, ist `COUNT_USE_AFTER_RELEASE`. Ein aus dem Speicher gelesener Zeiger bringt
  keinen Anteil mit: Er darf bis zum nächsten Aufruf benutzt werden, der den gespeicherten
  freigeben könnte, und erst nach dem Nehmen eines Anteils an eine andere Funktion übergeben
  werden.
- Ein gespeicherter Zeiger hält seinen Anteil: Eine Zuweisung über einen, der noch einen Zeiger
  enthalten kann, ist `COUNT_SLOT_OVERWRITTEN`, ihn nach der Freigabe stehen zu lassen ist
  `COUNT_SLOT_DANGLING`. Den alten Zeiger vor dem Ersetzen in eine lokale Variable zu lesen
  und `dst = src; src = NULL;` sind Verschiebungen und werden als solche verfolgt.
  Den Speicher freizugeben, in dem ein Zeiger liegt — `free(h)`, während `h->buf` noch gesetzt
  ist —, verliert den Anteil auf dieselbe Weise und ist `COUNT_LEAK`: zuerst jeden Zeiger
  freigeben. Die Elemente eines Arrays oder einer Tabelle gelten als freigegeben, wenn eine
  Schleife sie einzeln freigegeben hat; koichiro prüft nicht, ob die Schleife jedes Element erreicht.
  In C++ gilt dasselbe für `delete` und `delete[]`; eine Klasse mit eigenem Destruktor gibt ihre
  Member dort frei, und der Destruktor wird darauf geprüft.
- Die Retain- und die Release-Funktion werden gegen die Deklaration geprüft: genau ein
  Inkrement (`COUNT_RETAIN_MISMATCH`), genau ein Dekrement, und das Objekt wird genau dort
  freigegeben, wo der dekrementierte Zähler als null erkannt ist (`COUNT_RELEASE_MISMATCH`).
  Die Funktion, die ein Objekt alloziert, setzt seinen ersten Zählerstand; jeder andere
  Schreibzugriff auf den Zähler ist `COUNT_DIRECT_WRITE`, und das direkte Freigeben eines
  geteilten Objekts ist `COUNT_DIRECT_FREE`. `destroy: f` in der Deklaration benennt einen
  Helfer, dem die Release-Funktion das Objekt bei null übergibt.
- Einfache und atomare Zähler (`atomic_fetch_add` / `atomic_fetch_sub`, die Builtins
  `__atomic_*` und `__sync_*`) werden gelesen; ebenso C++-Memberfunktionen (`p->AddRef()`,
  `delete this`), wobei ein mit `new` erzeugtes Objekt mit dem Zählerstand beginnt, den seine
  Klasse ihm gibt.
- Was die Prüfung nicht verfolgen kann, ist `COUNT_UNPROVEN` und wird nie als harmlos
  angenommen: ein gezählter Zeiger, der an eine Funktion ohne Rumpf und ohne Vertrag übergeben
  wird, dessen Adresse genommen wird, ein als Ganzes kopierter Halter (`*dst = *src`,
  `memcpy`), ein rückwärts gerichtetes `goto`.

### Initialisierung (`@initcheck`) und getaggte Unions (`@typecheck`)

- `// @initcheck` über einer Funktion oder auf Dateiebene: Eine ohne Initialisierer deklarierte
  skalare oder Zeiger-Variable muss auf jedem Pfad zugewiesen werden, bevor sie gelesen wird,
  sonst `USE_OF_UNINITIALIZED`.
- `// @typecheck` plus `// @variant(<member>: <tag> == <value>)` pro Union-Member: Die Verwendung
  eines Members auf einem Pfad, auf dem sein Tag nicht bewiesen ist (`if (n->tag == 1)` oder
  `case 1:` auf dem Tag), ist `TYPE_CONFUSION`.

### C++

`// @raii` (oder `// @raii(Name)`) markiert eine Klasse, deren Destruktor freigibt, was sie
besitzt, und koichiro prüft, dass der Destruktor das tut: Ein Element, das ein Konstruktor, seine Initialisierungsliste
oder ein Standard-Elementinitialisierer belegt und das kein eigener Destruktor der Klasse freigibt
(keiner geschrieben oder `= default` ist der des Compilers, der nichts freigibt), ist ein `LEAK`. Ein
Destruktor, dessen Klasse einen in einer anderen Datei definierten Konstruktor hat, ist
`RAII_CONSTRUCTOR_ELSEWHERE`: Was freizugeben ist, ist nicht im Blick. Eine solche Klasse ohne eigene
Kopieroperationen zu kopieren, ist `MISSING_COPY_CONTROL`, und ein `operator=`, der freigibt,
bevor er seine Quelle liest, ist `SELF_ASSIGN_UNSAFE`. Ein abgeleitetes Objekt über eine Basisklasse ohne virtuellen
Destruktor mit `delete` freizugeben, ist `DELETE_NONVIRTUAL_BASE`. `std::unique_ptr` / `std::shared_ptr`,
`std::move`, `.get()` / `.release()` / `.reset()`, Lambdas und Exception-Pfade
(`LEAK_ON_THROW`, `try` / `catch`, `noexcept` / `// @nothrow`) werden modelliert. Was ein Objekt einer Klasse enthält, aus dem verschoben wurde, legt die Sprache nicht fest; es zu
lesen – einen `std::string`, einen Container, eine Klasse des Programms –, bevor es neu zugewiesen
wurde, ist `USE_AFTER_MOVE` (bei Klassen der Standardbibliothek zählt auch `clear()`). Eine Klasse,
die ihren Zustand nach dem Verschieben selbst festlegt, erklärt das mit `// @valid_after_move`
(oder `// @valid_after_move(Name)`), und koichiro prüft das gegen Move-Konstruktor und
Move-Zuweisung der Klasse: Eine Erklärung, die sich nicht belegen lässt, bleibt wirkungslos, und
`VALID_AFTER_MOVE_NOT_ESTABLISHED` nennt den Grund. Einfache Datenstrukturen behalten ihren Wert
und werden nicht verfolgt. Die vollständige
Referenz stellt der MCP-Server als `koichiro://annotations` bereit ([Quelle](mcp/src/annotations.ts)).

### Nicht-lokale Sprünge (`setjmp` / `longjmp`)

`longjmp` verlässt eine Funktion, ohne irgendetwas danach auszuführen: keinen Aufräumcode und in
C++ keine Destruktoren. koichiro behandelt einen Aufruf von `longjmp` / `siglongjmp` als einen solchen
Ausgang und einen Aufruf einer mit `// @longjmps` deklarierten Funktion als möglichen:

- ein dort noch gehaltener roher Eigentümer ist `LEAK_ON_LONGJMP`;
- in C++ ist ein Objekt im Gültigkeitsbereich mit nicht-trivialem Destruktor
  `LONGJMP_SKIPS_DESTRUCTOR` (C++ macht den Sprung zu undefiniertem Verhalten). Ob ein Destruktor
  trivial ist, wird clang gefragt: `std::string` wird gemeldet, `std::array<int, 3>` nicht;
- eine Funktion, die direkt oder über einen `@longjmps`-Callee einen longjmp erreichen kann, ohne
  selbst `@longjmps` zu deklarieren, ist `UNDECLARED_LONGJMP` — so wandert die Deklaration bis zu
  jedem Aufrufer hinauf.

Eine Bibliotheksfunktion, die Sie nicht ändern können, wird in einem Overlay-Header per Namen
deklariert: `// @longjmps(png_error)` oder `// @contract png_error { longjmps }`.

Ein `if` oder `switch`, dessen gesamte Bedingung ein setjmp ist, ist der Landepunkt eines longjmp
nach `b`: `if (setjmp(b))`, `!setjmp(b)`, `setjmp(b) == 0` / `!= 0` oder `switch (setjmp(b))`,
wobei case 0 die erste Rückkehr ist und die übrigen Fälle die Landepunkte eines Sprungs sind. Er
darf in beliebiger Tiefe der Funktion stehen. Jeder Aufruf, der nach `b` springen kann, ist ein
Pfad in den Code, in dem er landet, und koichiro analysiert diesen Code und was ihm folgt von all
diesen Pfaden aus: Eine Freigabe, die auf einem davon nicht passt, wird gemeldet wie auf jedem
anderen Pfad, etwa ein `DOUBLE_FREE`, wenn der Sprung erst nach der Freigabe erfolgt. Ein Sprung
kehrt zu einem setjmp zurück, der vor ihm ausgeführt wurde: weiter vorn im Quelltext oder weiter
hinten in einer Schleife um beide. Ist kein solcher setjmp sicher ausgeführt (einer in einem
`if`-Block oder der erste Durchlauf einer Schleife), kann der Sprung auch die Funktion verlassen
und wird zusätzlich als Ausgang geprüft. Ob ein Sprung nach `b` geht, wird aus seinem deklarierten
jmp_buf gelesen, geschrieben als Ausdruck, in dem `$N` oder ein Parametername für das Argument des
Aufrufs steht:

```c
/* @contract png_error { longjmps: png_jmpbuf($1) } */   // in einem Overlay-Header
// @longjmps_to(parse_fail)                               // inline, über einer Deklaration
```

Ein Sprung zu einem anderen Puffer verlässt stattdessen die Funktion; ein Sprung ohne deklarierten
Puffer ist `UNKNOWN_LONGJMP_TARGET`, und ein deklarierter Puffer, zu dem der Rumpf nicht springt,
ist `LONGJMP_TARGET_MISMATCH`. Eine lokale Variable, die nicht `volatile` ist, zwischen dem setjmp
und dem Sprung geändert und danach auf einem Pfad des Sprungs gelesen wird – im Landezweig oder
dahinter –, bevor sie neu zugewiesen wurde, ist `SETJMP_CLOBBERED`: Ihr Wert ist dort unbestimmt.
Ein setjmp in jeder anderen Form (als Ausdrucksanweisung, als Schleifenbedingung, in einer
Zuweisung oder in einem `try`-Block) ist `UNSUPPORTED_SETJMP`.

### Nebenläufigkeits-Annotationen (verifiziert unter `@threadsafe`, Advisory außerhalb)

In einem `@threadsafe`-Bereich (Funktion oder Datei) werden diese durch den
Lock-gehalten-Typestate-Durchlauf **verifiziert**, default-red:

- `// @guarded_by(<field>: <lock>)` (an einer Funktion) oder `// @guarded_by(<lock>)` (an einem
  Struct-Member): Ein Zugriff, ohne dass der Lock nachweislich gehalten wird, ist
  `UNGUARDED_ACCESS`; die Adresse des geschützten Feldes zu nehmen, ist `GUARDED_ESCAPE`.
- Ein Feld einer Struktur, die auch einen Lock enthält, ohne jede Deklaration ist
  `UNDECLARED_SHARED_FIELD`. Deklarieren Sie es mit `@guarded_by` oder mit `// @set_once`, wenn es
  vor dem Teilen des Objekts geschrieben und danach nur gelesen wird (ein späteres Schreiben ist
  `SET_ONCE_WRITTEN`). Locks, Bedingungsvariablen, Atomics und `const`-Felder brauchen keine.
- `// @unshared(<Parameter>)` an einer Funktion: Während des Aufrufs erreicht kein anderer Thread das
  Objekt (es wird auf- oder abgebaut), seine Felder brauchen dort keinen Lock. Jeder Aufrufer wird
  geprüft: mit einem möglicherweise geteilten Objekt ist der Aufruf `NOT_UNSHARED`. Nichts wird
  geglaubt: Ein im Aufrufer erzeugtes Objekt gehört ihm, bis es gespeichert oder einem Thread
  gegeben wird, und wieder, sobald alle diese Threads gejoint sind (`pthread_create` /
  `pthread_join`, auch über ein Array von Threads).
- Eine lokale Variable, die benutzt oder per `return` verlassen wird, während ein Thread mit ihrer
  Adresse noch laufen kann, ist `LENT_TO_THREAD`.
- Eine Struktur ohne Lock oder eine für alle Threads erreichbare Variable ohne Deklaration ist
  `UNDECLARED_SHARED_DATA`, einmal je Typ und Funktion. Schließen Sie den Code, der sie unter einem
  Lock benutzt, zwischen `// @lock_start(<Name>: <Lock>)` und `// @lock_end(<Name>)` ein: Was er
  benutzt, gilt dann als durch diesen Lock geschützt, dort und überall sonst in der Datei. Gemeinsam
  analysierte Dateien werden verglichen: andere Namen für dieselben Daten oder ein anderer Lock für
  denselben Namen ist `LOCK_SECTION_MISMATCH`. Ohne Namen: `// @lock_start(<Lock>)` …
  `// @lock_end(<Lock>)`.
- `// @confined` an einer solchen Struktur oder Variable: Nur ein Thread zur selben Zeit benutzt sie.
  `CONFINED_SHARED`, wenn ein Objekt benutzt wird, während ein Thread es hat oder nachdem es für
  andere gespeichert wurde, oder wenn die Aufrufe zeigen, dass mehrere Threads die Variable
  erreichen. `// @confined(<Name>)` nennt eine Struktur, die Sie nicht annotieren können.
- Ein einfacher Zeiger (`int *p`) ist so geschützt wie das, woraus er stammt: aus einem
  `@guarded_by`-Feld braucht er denselben Lock, aus einem `@set_once`-Feld darf nur gelesen werden.
  Der Lock in `@guarded_by` kann auch global oder eine `@lock_class` sein.
- Lock-Ausgleich: `LOCK_LEAKED` / `DOUBLE_LOCK` / `UNLOCK_WITHOUT_LOCK` / `LOCK_NOT_FOLLOWED`.
- `// @acquires(<lock>)` / `// @releases(<lock>)`: im Rumpf verifiziert (`LOCK_NOT_ACQUIRED`)
  und an Aufrufstellen verbraucht; `// @requires_lock(<lock>)` an einem Callee:
  `REQUIRED_LOCK_NOT_HELD`.
- `// @lock_order(<a> < <b>)`: `LOCK_ORDER_VIOLATION` (AB-BA-Deadlock — eine Garantie, die Rust
  nicht gibt); widersprüchliche Deklarationen sind `LOCK_ORDER_CONFLICT`. `// @lock_class(<X>)`
  benennt die Identität eines Locks, sodass Reihenfolgen und Verträge über Funktionen und Dateien
  hinweg übereinstimmen; zwei Instanzen einer Klasse brauchen eine kanonische Reihenfolge
  (`SAME_CLASS_NO_ORDER`).
- `// @calls(<fn>, ...)` an einem Funktionszeiger: seine deklarierten Ziele; ein nicht
  deklarierter indirekter Aufruf unter einem Lock ist `UNDECLARED_INDIRECT_CALL`, eine Zuweisung
  außerhalb der Menge `UNDECLARED_FN_TARGET`.

Außerhalb eines `@threadsafe`-Bereichs parst koichiro sie und gibt sie mit `severity: "advisory"`
aus (`GUARDED_BY`, `REQUIRES_LOCK`, `ACQUIRES`, `RELEASES`, `LOCK_ORDER`);
**Advisory-Befunde blockieren niemals den Build** — sie sind Direktiven für einen
KI-/menschlichen Prüfer. `// @llm <freeform>` → `LLM_REVIEW` ist eine Freitext-Anweisung, die
dem Prüfer sagt, was zu prüfen ist.

### Mini-Format (Engine-Fixtures)

```
@mem <scoped::name> { size: <id>, free: <id>, owner: <id> }
alloc <var> <resource> | copy <dst> <src> | interior <dst> <src> <off>
use <var> | free <var> | move <var> | if / else / endif
```

## Heute erkannt

Deterministisch (`error` / `warning`): `DOUBLE_FREE`, `USE_AFTER_FREE`,
`USE_AFTER_MOVE`, `LEAK`, `FREE_INTERIOR`, `MOVE_INTERIOR`, `FREE_AFTER_MOVE`,
`MOVE_AFTER_FREE`, `DOUBLE_MOVE`, `WRONG_DEALLOCATOR`, `NULL_DEREF` (eines möglicherweise
nullen Zeigers und — gesondert ausgewiesen — eines Zeigers, von dem koichiro weiß, dass er null IST:
`free(p); p = NULL; *p`, oder ein Lesen nach einer Freigabe, die als NULL-zurückgebend deklariert
ist), `CONTRACT_NOT_HONORED`, `OWNED_RETURN_UNPROVEN`, `UNUSED_MUST_USE`, `DANGLING_RETURN` (Rückgabe eines Zeigers in
eine lokale Variable / eines freigegebenen Zeigers), `BORROW_FREED` (ein `@borrows` /
Arena-Objekt einzeln freigegeben), `BORROW_OUTLIVES_OWNER` (Verwendung, nachdem der Eigentümer /
die Arena weg ist), `UNCONTRACTED_ESCAPE` / `UNCONTRACTED_RELEASE` (ein besessener Zeiger
überschreitet eine Callee- / Freigabe-Grenze, die keinen Besitzvertrag deklariert — die
default-red-Disziplin), `UNSTRUCTURED_GOTO` (ein rückwärtsgerichtetes / verschachteltes /
berechnetes goto, das koichiro zu modellieren ablehnt), `LOOP_FIXPOINT_LIMIT` (eine Schleife, deren
Analyse innerhalb ihres Iterationslimits nicht konvergiert, abgelehnt statt aus einer
unvollständigen Sicht beurteilt),
`LEAK_ON_THROW` (C++: ein roher Eigentümer, der noch gehalten wird, wo ein Callee ohne
nothrow-Garantie — oder ein einfaches `new` — abwickeln kann; RAII-Eigentümer sind ausgenommen,
`noexcept` / `@nothrow` / `-fno-exceptions` sind die Beweise; innerhalb eines `try` landen die
abwickelnden Ausgänge in den Handlern, die ab ihrer Vereinigung geprüft werden),
`LEAK_ON_LONGJMP` / `LONGJMP_SKIPS_DESTRUCTOR` / `UNDECLARED_LONGJMP` (ein roher Eigentümer oder in
C++ ein Objekt mit nicht-trivialem Destruktor, das noch im Gültigkeitsbereich ist, wo ein Aufruf
`longjmp`en kann; eine Funktion, die einen longjmp erreichen kann, ohne `@longjmps` zu deklarieren),
`UNKNOWN_LONGJMP_TARGET` / `LONGJMP_TARGET_MISMATCH` (ein Sprung mit undeklariertem oder nicht
dem deklarierten jmp_buf), `SETJMP_CLOBBERED` (eine nicht-volatile lokale Variable, gelesen wo ein
longjmp landet), `UNSUPPORTED_SETJMP` (ein `setjmp` in einer Form, die koichiro nicht modelliert),
`FINALLY_BYPASSED` (ein besitzender Ausgang umgeht einen deklarierten `@goto_finally`-Trichter),
`BORROW_ESCAPES` (der Rumpf speichert einen `@borrows`-Zeiger oder übergibt ihn an eine Funktion,
die das könnte),
`DISTINCT_ALIASED` / `DISTINCT_UNPROVEN` (als `@distinct` deklarierte Objekte, die dasselbe sind
oder sein können),
`COUNT_OVER_RELEASE` / `COUNT_NO_SHARE` / `COUNT_LEAK` / `COUNT_USE_AFTER_RELEASE` / `COUNT_SLOT_OVERWRITTEN` /
`COUNT_SLOT_DANGLING` / `COUNT_DIRECT_WRITE` / `COUNT_DIRECT_FREE` / `COUNT_RETAIN_MISMATCH` /
`COUNT_RELEASE_MISMATCH` / `COUNT_UNPROVEN` (die Anteile eines als `@refcounted` deklarierten Typs),
`UNIQUE_ALIASED` / `UNIQUE_UNPROVEN` / `UNIQUE_ESCAPES` (ein `@unique`-Parameter, den ein anderes
Argument erreicht oder den der Rumpf behält),
`FREE_NONHEAP` (ein `free` eines Zeigers in Stack- oder anderen Nicht-Heap-Speicher),
`BORROW_MOVED` / `UNCONTRACTED_MOVE` (ein Move aus einem Borrow heraus oder in einen Callee, der
keine Übernahme deklariert), `REALLOC_UNVERIFIED` / `REALLOC_SELF_REASSIGN` (ein `realloc`, dessen
Ergebnis vor der Verwendung nicht geklärt ist oder dessen einziges Handle überschrieben wird),
`MISSING_COPY_CONTROL` / `SELF_ASSIGN_UNSAFE` / `DELETE_NONVIRTUAL_BASE` / `RAII_CONSTRUCTOR_ELSEWHERE` (C++), `UNSUPPORTED_CONSTRUCT` (eine Allokation oder
Freigabe in einem Konstrukt, das koichiro nicht modelliert, abgelehnt statt verworfen), sowie die
Hygieneprüfungen `UNKNOWN_RESOURCE` / `STALE_UNSAFE`. Unter den Opt-in-Achsen:
`UNVALIDATED_INDEX`, `UNVALIDATED_SIZE`, `INAPPROPRIATE_BOUND`, `INDEX_MAYBE_NEGATIVE`,
`UNGUARDED_INVARIANT_WRITE`, `INVARIANT_NOT_MAINTAINED` (`@spatial`), `USE_OF_UNINITIALIZED`
(`@initcheck`), `REF_INVALIDATED`, `REF_UNPROVEN`, `REF_RETURN_UNDECLARED`, `REF_RETURN_UNPROVEN`, `REF_NOT_PRESERVED` (`@refcheck`), `TYPE_CONFUSION` (`@typecheck`) sowie `UNGUARDED_ACCESS`, `GUARDED_ESCAPE`,
`UNDECLARED_SHARED_FIELD`, `SET_ONCE_WRITTEN`, `UNDECLARED_SHARED_DATA`, `CONFINED_SHARED`, `NOT_UNSHARED`, `LENT_TO_THREAD`, `LOCK_SECTION_MISMATCH`, `LOCK_NOT_FOLLOWED`,
`LOCK_LEAKED`, `DOUBLE_LOCK`, `UNLOCK_WITHOUT_LOCK`, `LOCK_NOT_ACQUIRED`,
`REQUIRED_LOCK_NOT_HELD`, `LOCK_ORDER_VIOLATION`, `SAME_CLASS_NO_ORDER`,
`UNDECLARED_INDIRECT_CALL`, `UNDECLARED_FN_TARGET`, `FN_TARGET_UNPROVEN`, `FN_TARGETS_NOT_KEPT` (`@threadsafe`). Schleifen
(`for`/`while`/`do` und deklarierte Goto-Loops) werden durch einen **beschränkten Fixpunkt** bis
zur Konvergenz analysiert, sodass iterationsübergreifende Gefahren erkannt werden;
`break`/`continue` und vorwärtsgerichtete Goto-Aufräumleitern werden modelliert; Lecks werden an
jedem Funktionsausgang geprüft.

Advisory (`advisory`-Schweregrad, blockiert nie — für die Prüfschicht): `GUARDED_BY`,
`REQUIRES_LOCK`, `ACQUIRES`, `RELEASES`, `LOCK_ORDER`, `LOCK_ORDER_CONFLICT`,
`LLM_REVIEW`, `ESCAPE_UNCHECKED` (Besitz, der in ein Feld gespeichert wird, das koichiro nicht
verfolgt — die Grenze wird sichtbar gemacht, nicht stillschweigend verworfen),
`POSSIBLE_DOUBLE_FREE` / `POSSIBLE_USE_AFTER_FREE` (ein unvertraglicher Callee, dessen sichtbarer
Rumpf das Argument freigibt — ein Hinweis, bis `@frees` deklariert wird, was es bestätigt),
`CONTRACT_UNBOUND` (ein Vertrag, der einen Parameter benennt, den die Signatur nicht hat) und
`UNKNOWN_VAR` (koichiro hat an dieser Stelle keinen Ursprung für ein Handle erfasst, daher wird dort
nichts geprüft — ein Stolperdraht für koichiros eigene Buchführung, nie eine Aussage über den Code).

## Demonstriert: `unsafe` in Rust → verifiziert, ohne `@unsafe`, in koichiro

Eine doppelt verkettete Liste mit Rückverweisen (`prev` *und* `next`) benötigt
`unsafe`-Rohzeiger in sicherem Rust (oder `Rc<RefCell<…>>`/`Weak`, was zur
*Laufzeit* geprüft wird): der Borrow-Checker kann den geteilten, zyklischen Besitz
der Verkettung nicht ausdrücken — die std-`LinkedList` selbst ist mit `unsafe`
gebaut.

Dieselbe Struktur unter koichiros `@arena`-Disziplin ([`demo/dll.c`](demo/dll.c))
verifiziert **speichersicher ohne `@unsafe`**:

```
$ koichiro demo/dll.c
demo/dll.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

Jeder Knoten lebt in der Arena, die zyklischen `prev`/`next`-Zeiger teilen die
Lebensdauer der Arena, kein Knoten wird einzeln freigegeben, und nichts wird nach
der Zerstörung der Region verwendet — alles statisch geprüft, auf allen Pfaden. Wo
sicheres Rust `unsafe` erzwingt, um die zyklischen Verweise *auszudrücken*,
*verifiziert* koichiro sie unter einer deklarierten, geprüften Disziplin.

**Ehrlicher Geltungsbereich.** Dies ist Speichersicherheit (kein Use-after-Free /
Double-Free / Leck / Use-after-Region-Free / Einzel-Free) unter der *deklarierten*
`@arena`-Disziplin — **nicht** Rusts volle Garantie: sie erzwingt weder
Aliasing-XOR-Mutation (`&mut`) noch Datenrennen-Freiheit, und die Arena tauscht
Speicher (die gesamte Region wird auf einmal freigegeben) gegen die Einfachheit
ein. Die Behauptung ist eng und real: koichiro kann eine *Disziplin beherbergen*
(Region-Besitz), unter der dieses Muster statisch prüfbar ist, wo eine Sprache mit
einem einzigen Modell auf `unsafe` herabsteigen muss. Vergleiche
[`demo/vec.c`](demo/vec.c) (ein `Vec<i32>`-Äquivalent): manuelles `malloc`,
gespeichert in ein Struct-Feld, verifiziert sauber, löst aber eine
`ESCAPE_UNCHECKED`-**Advisory** aus — der Besitz des Feldes wird ehrlich als
ungeprüft markiert, nicht stillschweigend weitergereicht.

## Auf einer Seite alloziert, auf der anderen freigegeben

Wie ein Objekt freigegeben wird, muss dazu passen, wie es alloziert wurde – auch wenn beides in
verschiedenen Dateien oder verschiedenen Sprachen geschieht. Eine Familie nennt die Funktionen,
die die Ressource erzeugen, und die Freigaben, die sie akzeptiert; ist eine dieser Funktionen in
einer Datei desselben Laufs definiert, weiß koichiro, was sie tatsächlich zurückgibt und was eine
freigebende Funktion tatsächlich aufruft, und vergleicht die Deklaration damit:

```cpp
// lib.c alloziert mit malloc:   /* @owns */ int *make_node(void) { … malloc … }
// @allocator node { alloc: make_node, free: delete }
```

```
user.cpp:7: error: 'node' is declared released with 'delete', but 'make_node' (lib.c:7) returns memory that is released with 'free' — releasing it any other way is undefined behaviour [DEALLOCATOR_MISMATCH]
```

Dasselbe gilt umgekehrt – ein Objekt, das eine C++-Datei mit `new` erzeugt und das anderswo als
mit `free` freigegeben deklariert ist – und innerhalb einer Datei (`alloc: malloc, free: delete`).
Eine Freigabe über Wrapper wird bis zum Ende verfolgt (`retire_node` ruft `drop_node` ruft
`free`). Eine Freigabe, die keine analysierte Datei definiert, lässt sich nicht vergleichen; über
sie wird nichts gemeldet.

## Ein Allocator, viele typisierte Destruktoren

Reale Projekte allozieren mit einem generischen Wrapper und geben über typisierte Destruktoren
darum herum frei. `free:` / `free_returns_null:` akzeptieren daher mehrere Freigabenamen — alle
gültige Freigaben der Familie, alles andere bleibt `WRONG_DEALLOCATOR` —, und `frees_fields:`
hält fest, dass ein solcher Destruktor auch die besessenen Felder des Objekts freigibt:

```c
// @allocator magick::mem { alloc: AcquireQuantumMemory AcquireKernelInfo …,
//                          free_returns_null: RelinquishMagickMemory DestroyKernelInfo …,
//                          frees_fields: DestroyKernelInfo … }
```

Einen Container freizugeben, während ein Feld noch besitzt, ist standardmäßig ein `LEAK` —
richtig für ein schlichtes `free(s)`, falsch für einen Destruktor, der genau dazu da ist, den
Graphen freizugeben; daher ist es die Deklaration, die das erlaubt, und eine nicht deklarierte
Freigabe bleibt RED.

Die Paare auf ImageMagick zu deklarieren, ERHÖHT die Zahl (689 → 729 über die 95 Dateien), was
die Hülle ist, die sich nach außen ausdehnt, und keine Regression: Ein Aufruf
`DestroyKernelInfo(kernel)` war vorher eine unvertragliche Grenze — koichiro konnte nicht sehen, dass
dort eine Freigabe stattfand, also wurde nichts, was hindurchging, geprüft — und ist jetzt eine
Freigabe, die es prüft, was wiederum die Frage aufwirft, wem das Objekt gehört. Es fand auch ein
echtes Leck: `OrderedDitherImage` (threshold.c) kehrt bei einem Fehlschlag von
`SetImageStorageClass` ohne das `DestroyThresholdMap` zurück, das jeder andere Ausgang ausführt.

*Gemessen im September 2026 an ImageMagick 7.1.2-27 mit dem damaligen Stand von koichiro; spätere Versionen von koichiro melden andere Gesamtzahlen.*

## Code mit Verträgen versehen, den Sie nicht bearbeiten dürfen

Jeder obige Vertrag muss über einer Deklaration stehen — und ein Drittanbieterprojekt bietet
keinen Ort, um einen hinzuschreiben. `@contract` benennt stattdessen die Funktion, sodass das
gesamte Vokabular aus einem zwangsweise eingebundenen (force-included) Overlay-Header
funktioniert, der nur aus Kommentaren besteht:

```c
// @contract qsort            { borrows: $1 }
// @contract DestroyKernelInfo { frees: $1 }
// @contract AddValueToSplayTree { borrows: $1, moves: $2 $3 }
```

Parameter werden sowohl über ihre POSITION (`$1`, 1-basiert) als auch über ihren Namen benannt,
was meist nötig ist: C-Header deklarieren Parameter häufig unbenannt, und die Aufrufstellen, die
den Vertrag brauchen, sehen nur den Prototyp.

Es ist derselbe Vertrag, aufgelöst über dieselbe Bindung — er wird also **geprüft, nicht
vertraut**. Eine `frees:`-Deklaration an einer Funktion, deren Rumpf in der Übersetzungseinheit
liegt, wird dagegen verifiziert (`CONTRACT_NOT_HONORED`, wenn er nicht freigibt); einen als
`borrows:` deklarierten Parameter freizugeben, ist `BORROW_FREED`; und das Deklarieren eines
Borrows lässt die Freigabe weiterhin beim Aufrufer, sodass ein übergebener und nie freigegebener
Zeiger zu einem sichtbaren `LEAK` wird statt zu einer unentscheidbaren Grenze. Ein Vertrag, der
einen Parameter benennt, den die Signatur nicht hat, bindet nichts — die Grenze bleibt RED, die
sichere Richtung, mit einer `CONTRACT_UNBOUND`-Advisory, die den Grund nennt.

Auf ImageMagicks MagickCore (95 Dateien, seine eigene Kompilierzeile) senken zehn
`borrows`-Deklarationen in
[`demo/imagemagick/koichiro_magick_api.h`](demo/imagemagick/koichiro_magick_api.h) die Befunde von 657
auf 626 und `UNCONTRACTED_ESCAPE` von 249 auf 216 — und bringen zwei neue `LEAK`s zum Vorschein,
was der Mechanismus bei der Arbeit ist: Eine deklarierte Grenze ist eine entscheidbare. Für eine
*Factory* ist `@allocator` vorzuziehen — den Namen in die `alloc:`-Liste einer Familie
aufzunehmen, benennt auch die Ressource und ihren Deallocator, sodass auch Lecks und
`WRONG_DEALLOCATOR` geprüft werden (das allein beseitigte 16 der 26 unvertraglichen Freigaben in
xml-tree.c).

*Gemessen im September 2026 an ImageMagick 7.1.2-27 mit dem damaligen Stand von koichiro; spätere Versionen von koichiro melden andere Gesamtzahlen.*

## Intrusive Listen: das Glied deklarieren, das Leeren deklarieren

Die andere C-Liste — Knoten auf dem Heap, über ein Feld verkettet, einzeln freigegeben — ist
keine Arena, und hier zeigt sich koichiros Ressourcenmodell pro Allokationsstelle. Jeder Knoten
stammt aus einem einzigen `malloc`, also sah koichiro eine Ressource, wo das Programm eine Kette von
Objekten hat: Eine Freigabe in einem Durchlauf las sich als Freigabe „der" Ressource und der
nächste Schritt als Use-after-Free.

Zwei Deklarationen machen die Kette prüfbar, und keine wird auf Vertrauen angenommen:

```c
/* @mem t::n { free: free, owner: cur, link: next } */   /* per resource… */
// @list Cluster { link: next }                           /* …or per record TYPE */

/* @drains(head) */
for (cur = head; cur != NULL; cur = nxt) { nxt = cur->next; free(cur); }
```

`link:` sagt, dass die Ressource ein KNOTEN einer über dieses Feld verketteten Sammlung ist,
sodass ein Durchlaufschritt ein weiteres Element ist statt eines Zeigers, den koichiro nicht
zuordnen kann, und eine Freigabe im Durchlauf ein ELEMENT entfernt. `@drains(head)` sagt, dass
eine Schleife jedes Element freigibt — und koichiro prüft das: Eine Schleife, die nichts freigibt,
ist `CONTRACT_NOT_HONORED`, eine Sammlung, die nichts leert, ist ein `LEAK`,
`free(cur); cur = cur->next;` ist ein `USE_AFTER_FREE`, einen Cursor zweimal freizugeben, bevor er
weiterrückt, ist ein `DOUBLE_FREE`, und jeder Cursor hängt, sobald die Sammlung geleert ist.

[`demo/list.c`](demo/list.c) ist das Ganze in 30 Zeilen — aufbauen, durchlaufen, leeren — und es
verifiziert sauber:

```
$ koichiro demo/list.c
demo/list.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

Die TYP-Form erreicht Code, den koichiro nicht bearbeiten kann. ImageMagicks Cluster-Liste wird in
neun Funktionen von `MagickCore/segment.c` durchlaufen; eine einzige reine Kommentarzeile in einem
zwangsweise eingebundenen Overlay
([`demo/imagemagick/koichiro_magick_lists.h`](demo/imagemagick/koichiro_magick_lists.h)) bringt diese
Datei von 83 auf 14 Befunde, wobei alle 54 `USE_AFTER_FREE` und 4 `DOUBLE_FREE` verschwinden.
Was ein Header nicht sagen kann, ist, welche Schleife die Liste leert — das ist eine Tatsache
über eine Anweisung —, daher bleiben diese Sammlungen RED, bis das Leeren an der Schleife
deklariert ist. Das ist die Frage, die koichiro stellen sollte, nicht eine, die es von außerhalb der
Datei beantworten kann.

*Gemessen im September 2026 an ImageMagick 7.1.2-27 mit dem damaligen Stand von koichiro; spätere Versionen von koichiro melden andere Gesamtzahlen.*

## Konfigurierte Low-Level-Verifikation (`--safety`)

Manche Eigenschaften von Low-Level-Code stehen überhaupt nicht im Quelltext: welche Funktionen in
einem Interrupt laufen, was eine Geräte-API tun darf, wie viel Stack ein Build verbraucht, welchen
Speicher eine DMA-Engine erreichen kann. `--safety=project.json` entnimmt sie einer Projektdatei
und Vertragsdateien und prüft den Quelltext dagegen:

```sh
koichiro --format=json --safety=demo/safety/project.json
```

Ein Profil kann Heap-Allokation, Blockieren, Warten und Rekursion verbieten sowie das, was über das
Programm hinausreicht: `network`, `process` (ein anderes Programm starten), `file_write` und `output`.
Die gängigen Funktionen der C-Bibliothek sind bekannt; `fopen(path, "r")` schreibt nichts,
`fopen(path, mode)` ist nicht entschieden und besteht nicht.

| Eigenschaft | Dokument |
|---|---|
| verbotene Effekte in einer Aufrufhülle (Allokation, Blockieren, Warten, Rekursion), pro Block oder Funktion | [Effekte](docs/configured_effects.md), [Rekursion](docs/configured_recursion.md), [Effekte pro Zustand](docs/configured_state_effects.md) |
| Ressourcen-Zustandsautomaten (Reihenfolge der Operationen, Endzustände, Ergebnisse je Rückgabewert) | [Protokolle](docs/configured_protocols.md), [Ergebnisse](docs/configured_protocol_results.md), [Blöcke](docs/configured_protocol_blocks.md), [Funktionsgrenzen](docs/configured_function_boundaries.md) |
| von asynchronen Operationen geliehene Puffer (keine Änderung, Freigabe oder Wiederverwendung vor Abschluss) | [asynchrone Borrows](docs/configured_async_borrows.md), [Kapazität](docs/configured_borrow_capacity.md), [Ausrichtung](docs/configured_borrow_alignment.md), [Puffermarkierungen](docs/configured_buffer_marks.md), [schreibgeschützter Speicher](docs/configured_storage_permissions.md) |
| Ausführungskontexte (Interrupt, Thread) und die APIs, die jeder erlaubt | [Kontexte](docs/configured_contexts.md) |
| Bereich und Ausrichtung von Lese-, Schreib- und API-Zugriffen | [Quelltextzugriffe](docs/configured_source_access.md), [API-Kapazität](docs/configured_access_capacity.md), [API-Ausrichtung](docs/configured_access_alignment.md), [zurückgegebene Zeiger](docs/configured_return_pointer.md), [Zeiger-Neuzuweisung](docs/configured_pointer_bindings.md) |
| Schleifen und Zähler in geordneten Prüfungen | [for](docs/configured_for_loops.md), [do-while](docs/configured_do_while.md), [vorzeichenlose Aktualisierungen](docs/configured_unsigned_updates.md), [Integer-Parameter](docs/configured_integer_parameters.md) |
| Allokationsverträge, Pool- und Heap-Grenzen, Speicherregionen | [Allokation](docs/configured_allocation.md), [Speicherregionen](docs/configured_memory_regions.md) |
| Aufruftiefe und Stack-Verbrauch (aus der `-fstack-usage`-Ausgabe des Compilers) | [Aufruftiefe](docs/configured_call_depth.md), [Stack-Verbrauch](docs/configured_stack_usage.md) |
| MMIO-Registerkarten (nur lesbar / nur schreibbar, Write-1-to-Clear, Read-to-Clear, reservierte Bits, Zugriffsbreite, erforderliche Barrieren) | [MMIO](docs/configured_mmio.md) |
| von einem externen WCET-Werkzeug gelieferte Ausführungszeitschranken, an den Build gebunden | [Ausführungszeit](docs/configured_execution_time.md) |
| Bindung von Vertragsdateien an die Quelltexte, Kompilieroptionen und das Ziel, für die sie geschrieben wurden | [Artefakte](docs/configured_contract_artifacts.md), [Kompilierung](docs/configured_contract_compilation.md), [Ziel](docs/configured_contract_target.md) |

Jede Verpflichtung wird als `verified`, `conditional` (gilt unter externen Verträgen, die das
Ergebnis als Annahmen auflistet), `unverified` oder `violation` gemeldet. Alles, was koichiro nicht
auflösen kann, ist `unverified`, und der Lauf besteht nur, wenn jede Verpflichtung `verified` ist
oder `conditional` unter Annahmen, die die Projektdatei ausdrücklich akzeptiert. Die obigen
Dokumente sind auf Japanisch, und jedes gibt an, was es nicht abdeckt.
[`demo/safety/`](demo/safety/) und [`demo/dma/`](demo/dma/) sind ausgearbeitete Beispiele auf
fiktiven Geräten.
[`demo/littlefs/`](demo/littlefs/README.md) misst die Effektprüfung an littlefs gegen den Aufrufgraphen
des Compilers: 2.774 Urteile, keines falsch.
[`demo/freertos/`](demo/freertos/README.md) misst auf dieselbe Weise die Prüfung des Ausführungskontexts am
FreeRTOS-Kernel — welche exportierten Funktionen in einem Interrupt laufen dürfen: 5.412 Urteile,
keines falsch.
[`contracts/c-library.contracts.json`](contracts/c-library.contracts.json) ist ein Vertragspaket für
die C-Stringfunktionen und Compiler-Builtins, das ein Projekt einbinden kann.

## Was ein GREEN verspricht und was nicht

Ein GREEN bedeutet: Innerhalb der ausgeführten Prüfungen, auf dem Code, den koichiro analysiert hat,
entspricht jeder Pfad den deklarierten Verträgen. Es bedeutet nicht:

- **Sicher über die eingeschalteten Achsen hinaus.** In einer Datei ohne `@spatial` wurden keine
  Grenzen geprüft; wo `@koichiro` einen Teil einer Datei markiert, wurde im Rest nichts geprüft.
- **Sicher über die Verträge hinaus.** Einem Vertrag auf Code, den koichiro nicht gesehen hat, wird
  vertraut, und er wird als vertrauenswürdige Grenze aufgeführt; `@unsafe` ist das Wort des
  Autors und wird ebenfalls aufgeführt. `verified` ist die Antwort, bei der nichts auf Vertrauen
  angenommen wird.
- **Sicher über das hinaus, was der Build definiert.** Vom Präprozessor ausgeschlossener Code, eine
  andere `compile_commands.json` oder ein anderes Ziel wurden nicht analysiert.

Was koichiro nicht modellieren kann, lehnt es ab, statt es zu überspringen: `UNSTRUCTURED_GOTO`
(rückwärtsgerichtete Gotos, Sprünge zu verschachtelten Labels, berechnete Gotos),
`LOOP_FIXPOINT_LIMIT`, `UNSUPPORTED_CONSTRUCT` und `unverified` unter `--safety`. Bei großem realem
Code sind diese Ablehnungen Teil des Ergebnisses — eine Funktion, die eine enthält, bleibt RED,
bis sie umstrukturiert oder deklariert wird.

Wenn Sie ein GREEN finden, das keines sein sollte, melden Sie es bitte mit einer minimalen
Reproduktion: Das ist die schwerwiegendste Art von Fehler, die koichiro haben kann.

## Architektur

Die Analyse-Engine ist vom Frontend entkoppelt: Sie arbeitet auf einer frontend-unabhängigen
IR, sodass das Parsen von C/C++ ein austauschbarer Teil ist.

```
*.c / *.cpp  ──▶ libclang front-end  ┐
                 (src/frontend_c.nim) ├─▶ Program IR ─▶ typestate engine ─▶ diagnostics
*.mc         ──▶ mini-format parser  ┘   (src/ir.nim)   (src/analyze.nim)
                 (src/parse.nim)
```

| Datei | Rolle |
|---|---|
| `src/ir.nim` | frontend-unabhängige IR (`Program`: Ressourcen + Anweisungsbaum) |
| `src/analyze.nim` | Typestate-Engine (Ursprünge, May-Set-Zusammenführung, Schleifen-Fixpunkt, Leck-Scan, Abdeckung) |
| `src/clang.nim` | minimales libclang-FFI (By-Value-Strukturen passend zum C-ABI) |
| `src/frontend_c.nim`, `src/cfront_*.nim` | überführen echtes C/C++ und die Annotationskommentare in `Program` |
| `src/annotations/` | Registry des Annotationsvokabulars |
| `src/compile_db.nim` | extrahiert Parse-Flags aus `compile_commands.json` |
| `src/safety_config.nim`, `src/safety_check.nim` | `--safety`: Projekt- und Vertragsdateien, konfigurierte Prüfungen |
| `src/effect_facts.nim`, `src/protocol_*.nim` | `--safety`: Effekte der Aufrufhülle, Zustandsautomaten und Borrows |
| `src/parse.nim` | Mini-Format-Parser (Engine-Fixtures) |
| `src/koichiro.nim` | CLI: Verteilung nach Dateiendung, Ausgabe der Diagnosen |

## Andere Sprachen: das IR-Austauschformat (experimentell)

Die Engine liest keinen Quelltext: Ein Frontend senkt jede Funktion auf koichiros
Zwischendarstellung (IR) ab, und die Engine analysiert diese. Das C/C++-Frontend ist eingebaut.
Ein Frontend für eine andere Sprache kann außerhalb von koichiro liegen und seine Funktionen als
JSON-Datei übergeben, die koichiro wie eine C-Datei analysiert:

```sh
koichiro build/parser.koir.json
```

Das Format ist experimentell (`schemaVersion` 0) und trägt, was jede Prüfung der Engine liest:
Ownership und Kontrollfluss sowie die Fakten der Prüfungen von Grenzen, Sperren, Initialisierung,
Tagged Unions und Referenzen, die eine Beschreibung nennt, wenn sie sie enthält. Es trägt außerdem die
Aufrufe jeder Funktion, sodass eine beschriebene Einheit unter den `sources` eines
`--safety`-Projekts stehen und zusammen mit dem C-Code geprüft werden kann, den sie aufruft. koichiro lehnt eine
Beschreibung ab, die es nicht vollständig versteht, und das Frontend schreibt, was es nicht
übersetzen konnte, als Operation `unsupported`, die gemeldet wird. Siehe
[docs/ir_interchange.md](docs/ir_interchange.md) (Englisch).

## Tests

`tests/*.mc` treiben die Engine direkt an (17 Fälle), `tests/ir/*.koir.json` über das
IR-Austauschformat (100 Fälle). `tests/c/*.c` und `tests/cpp/*.cpp` tragen
diese Szenarien plus die annotationsspezifischen Prüfungen in echtem C und C++ (419 Fälle); der
Runner überführt jedes über libclang und prüft die erzeugten Diagnosen — **einschließlich ihrer
Quellzeile** — gegen die `//EXPECT CODE`-Marker in jeder Datei (in der Zeile selbst oder
`//EXPECT CODE@LINE`). Eine falsche Zeile oder eine fehlende / überzählige
Diagnose lässt die Suite fehlschlagen. `tests/run_tests_project.nim` prüft das projektweite
Abdeckungsergebnis, die `tests/run_tests_*.py`-Suiten prüfen `--safety` durchgängig, und
`demo/verify_three_state.py` prüft den [Drei-Zustands-Korpus](demo/README_three_state.md) und das
daraus generierte Material des MCP-Servers.

## Lizenz

koichiro steht unter der Apache License 2.0 ([LICENSE.md](LICENSE.md)). Material aus anderen Projekten
und dessen Lizenzen sind in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) verzeichnet.
