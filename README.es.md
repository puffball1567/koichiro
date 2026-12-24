# koichiro

[English](README.md) · [简体中文](README.zh.md) · [日本語](README.ja.md) · **Español** · [Português](README.pt.md) · [Français](README.fr.md) · [Deutsch](README.de.md)

**koichiro comprueba el código C y C++ frente a las reglas de seguridad de memoria que declara.** Escribes como comentarios, junto al código, quién posee un búfer, quién lo libera y cuánto dura un préstamo; koichiro comprueba, estáticamente y en cada camino, que el código hace lo que dicen esos comentarios. No es un compilador y no cambia tu build.

**Pensado para escribir C/C++ con agentes de IA.** A través de su [servidor MCP](#con-agentes-de-programación-con-ia-mcp), un agente comprueba el C/C++ que acaba de escribir, pregunta por qué aparece un hallazgo y cómo es la corrección, y repite hasta que las comprobaciones no informan de nada. La seguridad de memoria pasa a formar parte del ciclo de escritura del agente en lugar de una revisión posterior, y las anotaciones que escribe quedan en el código como reglas que koichiro sigue comprobando.

> Estado: **v0.5.3**, desarrollo temprano. Las interfaces, el vocabulario de anotaciones y la
> salida JSON aún pueden cambiar.
>
> Antes se llamaba **kenbi** (hasta la versión 0.3.4).

## Un primer vistazo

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

`@koichiro` somete el archivo a la comprobación de propiedad, y `@mem` declara un tipo de recurso y cómo se reserva y se libera. Cambia el retorno anticipado por `{ free(p); return NULL; }` y el archivo informa `ok — no findings from the checks that ran`, con código de salida 0. La línea `checked:` forma parte de cada resultado: la ausencia de hallazgos solo cubre las comprobaciones que enumera.

La tabla cuenta cada función para cada comprobación: la comprobación se ejecutó en ella, la función no contiene nada que la comprobación examine, o contiene algo y la comprobación no se ejecutó. `nothing left unchecked` es la proporción de funciones que están en los dos primeros grupos para todas las comprobaciones. Indica hasta dónde llegaron las comprobaciones, no decide el resultado, y una comprobación que se ejecutó puede haber informado hallazgos.

## En qué se diferencia

- **Declarado, no inferido.** koichiro no adivina qué significa el código. Lo comprueba frente a lo que declaran las anotaciones, así que un hallazgo es un lugar donde el código se aparta de una regla establecida, no un patrón que parece sospechoso.
- **Lo no demostrado no es verde.** Donde koichiro no puede mostrar que cada camino cumple las reglas, informa de un hallazgo, y lo que no puede modelar (un `goto` hacia atrás, por ejemplo) también lo informa en lugar de saltárselo. Un resultado sin hallazgos es la afirmación que koichiro respalda.
- **Cada camino, sin ejecutar el código.** Los sanitizers y las pruebas ven los caminos que se ejecutan; koichiro sigue cada camino a través de bucles, retornos anticipados, escaleras de limpieza con `goto` y excepciones de C++.
- **Determinista, con su alcance indicado.** La misma entrada da la misma salida, y cada resultado nombra las comprobaciones ejecutadas, los contratos en los que se apoya y cada `@unsafe` que silenció un hallazgo.
- **Adopción gradual.** Cada comprobación se activa por separado, por archivo, función o bloque, para que el código existente no se convierta en un muro rojo.

## Con agentes de programación con IA (MCP)

El [servidor MCP](mcp/README.md) da a un agente el verificador y el material para actuar en consecuencia:

| | qué recibe el agente |
|---|---|
| `check_memory_safety` | los hallazgos de koichiro, con un resumen que indica qué comprobaciones se ejecutaron sobre qué funciones, para que «sin hallazgos» nunca se lea como «seguro» |
| `explain_finding` | para un código de hallazgo o un identificador CWE: qué lo provoca, por qué una corrección a medias sigue fallando, y la corrección con el contrato que declara |
| `check_configured_safety` | para reglas que no son seguridad de memoria (`// @verify(profile)`, `--safety`): si una función y todo lo que llama se mantienen al margen de lo que su perfil prohíbe — asignación en el montículo, recursión, bloqueo — y en qué se apoya cada resultado |
| `koichiro://annotations` | la referencia de anotaciones |
| `koichiro://patterns` | formas seguras de C/C++ que koichiro acepta, junto a las formas inseguras que rechaza |

El ciclo es escribir → comprobar → explicar → corregir → volver a comprobar, y es koichiro, no el modelo, quien decide cuándo termina. El servidor también indica al agente que no repita en comentarios lo que una anotación ya dice: la anotación se comprueba, un comentario no.

El ciclo sobre [`demo/quickstart.c`](demo/quickstart.c), con las respuestas reales del servidor (a cada resumen le sigue el documento JSON completo de koichiro, omitido aquí):

1. El agente escribe `dup_name` y llama a `check_memory_safety`:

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

2. Llama a `explain_finding` con `LEAK` y recibe ejemplos desarrollados; el primero termina con la corrección:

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

3. Libera `p` en el retorno anticipado (`if (p[0] == '\0') { free(p); return NULL; }`) y vuelve a comprobar:

   ```text
   koichiro: no findings in 1 file(s) from the checks that ran. This is not a statement about anything outside the scope below.

   Scope — the result covers only this:
     - ownership, lifetime and null (`@koichiro`, or a file with no marker): checked in every function
     - NOT checked anywhere: bounds (`@spatial`); locks (`@threadsafe`); initialisation (`@initcheck`); tagged unions (`@typecheck`); references into managed storage (`@refcheck`)
     - all 1 function(s): every check either ran or had nothing to look at
     - verified (nothing taken on trust): 1 of 1 adopted memory-relevant functions
     - code the preprocessor excluded under these flags was not analysed
   ```

[`integrations/agent/`](integrations/agent/) contiene instrucciones equivalentes para Claude Code (`koichiro/SKILL.md`), agentes tipo Codex (`AGENTS.md`) y GitHub Copilot.

La configuración está en [`mcp/README.md`](mcp/README.md#configure-in-an-mcp-client).

## Qué comprueba

Cada comprobación se activa por separado:

| eje | activación | qué se comprueba |
|---|---|---|
| propiedad / tiempo de vida | `@koichiro` (o un archivo sin marcador) | use-after-free, double free, fugas en cada salida, use-after-move, desasignador incorrecto, retornos colgantes, tiempos de vida de préstamos y arenas, contratos declarados frente a los cuerpos de las funciones, propietarios RAII de C++, punteros inteligentes y vías de excepción |
| nulo | siempre, con `@nullable` / `@nonnull` | desreferencia de un puntero posiblemente nulo o que se sabe nulo, con estrechamiento sensible al flujo |
| límites | `@spatial` | un índice o tamaño no confiable que llega a un búfer necesita una comprobación de límites presente, suficiente y segura frente a desbordamiento; `@counted_by` e invariantes declarados de estructuras de datos (`@invariant` / `@maintains`) |
| inicialización | `@initcheck` | una variable local leída antes de asignarse en todas las vías |
| uniones etiquetadas | `@typecheck` + `@variant` | un miembro de unión usado donde su etiqueta no está demostrada |
| referencias | `@refcheck` + `@invalidates` / `@preserves` | un puntero, una referencia o un iterador dentro de un búfer o contenedor, usado tras una llamada que pudo reasignarlo o liberarlo |
| conteo de referencias | `@refcounted` en el tipo | cada participación tomada se devuelve exactamente una vez, nada se usa después de la última, los punteros guardados conservan la suya y las funciones de retención / liberación hacen lo que dice la declaración |
| locks | `@threadsafe` | acceso sin protección, locks desequilibrados, orden de locks declarado (deadlock AB-BA) |
| propiedades de bajo nivel | `--safety=project.json` | efectos prohibidos en un cierre de llamadas, máquinas de estados de recursos, profundidad de pila y de llamadas, regiones de memoria, MMIO y más — ver [Verificación configurada de bajo nivel](#verificación-configurada-de-bajo-nivel---safety) |

Un marcador escrito sobre una función cubre esa función; uno sin ninguna función en las pocas
líneas siguientes cubre todo el archivo. Para cubrir todo el archivo dondequiera que esté escrito
el marcador, añada `file`: `// @koichiro file`, `// @spatial file`, `// @refcheck file`.

Un front-end libclang baja («lowering») C / C++ real (leyendo `compile_commands.json`) a un motor
de typestate. Los bucles se analizan hasta un punto fijo acotado; las escaleras de limpieza con
`goto` hacia adelante, `break` / `continue` y `try` / `catch` se modelan, y todo lo que koichiro no
puede modelar se reporta en lugar de omitirse. La salida es texto o `--format=json`.

## Inicio rápido

Con un binario precompilado — Linux (x86-64), macOS (Apple silicon) o Windows (x86-64), desde la
[página de versiones](https://github.com/puffball1567/koichiro/releases):

```sh
# Debian / Ubuntu; for other systems see "Instalar libclang según el sistema operativo" below.
sudo apt-get install libclang1-14 libclang-common-14-dev
tar xzf koichiro-<version>-linux-x86_64.tar.gz
./koichiro-<version>-linux-x86_64/koichiro --version      # prints the libclang it found
./koichiro-<version>-linux-x86_64/koichiro path/to/file.c
```

El archivo contiene el ejecutable `koichiro`, el paquete de contratos para la biblioteca de C y las
licencias; colóquelo donde quiera. libclang no está incluida — koichiro usa la del sistema.

El binario de Linux necesita glibc 2.35 o posterior (Ubuntu 22.04, Debian 12). Para un sistema más
antiguo, para macOS en Intel y para Linux en arm64 no hay binario precompilado: compile desde el
código fuente. Los binarios se prueban con libclang 14 a 20 en Linux, el LLVM 18 de Homebrew en
macOS y LLVM 20 en Windows; la libclang de Xcode y de sus Command Line Tools está entre los lugares
donde se busca, pero no forma parte de esas pruebas.

Desde el código fuente:

```sh
# Nim 2.2 or later: https://nim-lang.org/install.html
sudo apt-get install libclang1-14 libclang-common-14-dev
git clone https://github.com/puffball1567/koichiro
cd koichiro
nimble build -d:release
./koichiro demo/quickstart.c
```

## Requisitos

- **libclang** 14 a 20: solo la biblioteca compartida (`.so` / `.dylib` / `.dll`), que se carga al
  iniciar koichiro. Las cabeceras `clang-c` no hacen falta.
- **las cabeceras integradas de clang** (`stddef.h`, `stdarg.h`, …), que libclang necesita para
  analizar cualquier archivo que incluya una. La mayoría de los paquetes de clang/LLVM las traen con
  la biblioteca; en Debian y Ubuntu son el paquete aparte `libclang-common-N-dev`.
- **Nim** >= 2.2 ([instalación](https://nim-lang.org/install.html)), solo para compilar desde el
  código fuente.

### Qué libclang se carga

koichiro busca libclang con los nombres y en los lugares que usan los paquetes del sistema:
`libclang.so` y `libclang-13..20.so` en Linux; el LLVM de Homebrew, las Xcode Command Line Tools y
Xcode en macOS; el `PATH` y `C:\Program Files\LLVM\bin` en Windows. Para indicar una usted mismo,
asigne a `KOICHIRO_LIBCLANG` la ruta de la biblioteca:

```sh
KOICHIRO_LIBCLANG=/usr/lib/llvm-18/lib/libclang.so.1 koichiro file.c
```

`koichiro --version` muestra la libclang cargada; si no se puede cargar ninguna, koichiro indica lo que
intentó y termina. Las cabeceras integradas se toman del directorio `lib/clang/<version>` junto a la
biblioteca cargada, salvo que la línea de compilación tenga su propio `-resource-dir`.
(`-d:koichiroLibclang=...` al compilar sigue fijando el valor por defecto de una compilación.)

## Compilación y pruebas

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

### Instalar libclang según el sistema operativo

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

**macOS** (LLVM de Homebrew, o las Xcode Command Line Tools)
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

- `koichiro --version` muestra la versión de koichiro y la libclang que cargó.
- `*.c *.cc *.cpp *.cxx` → front-end libclang (C o C++ según la extensión).
- `*.mc` → mini-formato.
- Para C/C++, los flags de análisis provienen de `compile_commands.json`: pásalo
  con `--compile-commands=PATH`, o se descubre automáticamente subiendo desde el
  archivo fuente. Todo lo que va tras `--` se añade a la línea de comandos de clang.
- Crear `compile_commands.json` puede ejecutar código del propio proyecto: la configuración de CMake
  ejecuta su `CMakeLists.txt`, y una herramienta que registra una compilación la ejecuta. Para
  código en el que no confía, créelo en un entorno aislado, o pase los archivos fuente
  directamente con los flags necesarios tras `--`. Aun así se usa una base de datos que se
  encuentre en un directorio superior; añada `--compile-commands=/dev/null` para no usar
  ninguna. Véase [SECURITY.md](SECURITY.md).
- `--project[=compile_commands.json]` analiza cada unidad de traducción que lista la base
  de datos. Los hallazgos de cada archivo siguen siendo suyos (las anotaciones tienen ámbito de
  archivo, y el análisis también) — lo que esto añade es el **cierre**: una llamada contratada a
  una función definida en otra unidad analizada se resuelve con el veredicto de esa unidad, de
  modo que un GREEN cuyo cierre de dependencias completo está analizado y es GREEN cuenta como
  *verificado*, y la frontera de confianza se reduce a lo que nada en el proyecto define (una
  biblioteca distribuida como binario, el sistema operativo, un borde FFI). Sin ruta, la base de
  datos se busca subiendo desde el primer archivo indicado.
- `--format=json` emite hallazgos legibles por máquina con códigos estables (para
  CI, editores y agentes); `--format=text` (por defecto) es legible para humanos.
- `--format=sarif` escribe los hallazgos como un registro SARIF 2.1.0, el formato que leen GitHub
  code scanning y otros servicios. Cada hallazgo lleva una huella que no depende de su línea, de
  modo que una alerta se sigue aunque el código a su alrededor se mueva.
- `--write-baseline=PATH` registra los hallazgos de una ejecución (y termina con `0`);
  `--baseline=PATH` informa después solo de los hallazgos que no están en ese registro, y solo
  ellos deciden el código de salida. Los hallazgos registrados siguen siendo hallazgos — la salida
  los cuenta y lo dice — pero no estorban mientras se adopta koichiro, o se activa una comprobación
  nueva, en código que ya tiene algunos. La correspondencia es por archivo, código y mensaje, no
  por línea. En JSON cada hallazgo recibe `baseline: "new" | "known"`; en SARIF, `baselineState`.
- `--safety=project.json` ejecuta las comprobaciones de bajo nivel configuradas descritas en
  [Verificación configurada de bajo nivel](#verificación-configurada-de-bajo-nivel---safety).
- Código de salida: `0` limpio · `1` problemas encontrados · `2` error de uso / análisis.

### En CI

Registre el punto de partida una vez y confírmelo en el repositorio; después, cada ejecución falla
solo por lo nuevo:

```yaml
- run: koichiro --format=sarif --baseline=koichiro-baseline.json --project > koichiro.sarif
- uses: github/codeql-action/upload-sarif@v3
  if: always()
  with:
    sarif_file: koichiro.sarif
```

Vuelva a ejecutar `koichiro --write-baseline=koichiro-baseline.json --project` cada vez que se corrijan
hallazgos, para que el registro se reduzca con ellos.


## Activación: archivo, función o bloque

`@koichiro` marca lo que está bajo disciplina — los hallazgos fuera de ello se descartan, de modo que
la adopción es gradual y nunca un muro de rojo. El marcador se aplica a lo que tenga debajo:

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

Un bloque bajo disciplina **no** pone bajo ella a su función: esos bloques se cuentan y se
reportan en su propia línea (`blocks adopted`), nunca se suman al recuento de funciones adoptadas.

## Distribuir contratos para una biblioteca

Un overlay de contratos es un archivo de comentarios — puede publicarse junto a una biblioteca, o
escribirlo un consumidor para una biblioteca que nunca ha oído hablar de koichiro. En ambos casos el
receptor tiene que saber qué describe, así que el overlay lo indica y koichiro comprueba lo que puede:

```c
// @contracts_for ImageMagick { version: 7.1.2-27, requires: MAGICKCORE_QUANTUM_DEPTH=16 }
// @allocator magick::mem { alloc: AcquireQuantumMemory, free_returns_null: RelinquishMagickMemory }
// @contract qsort { borrows: $1 }
```

- `requires:` se **comprueba** frente a la línea de compilación. Una build que contradice uno es un
  error (`CONTRACT_PACKAGE_MISMATCH`) — estos contratos se escribieron para una build distinta, así
  que lo que prometen puede no cumplirse. Una condición que la línea de compilación no resuelve se
  reporta como *no verificada*, nunca como satisfecha.
- `version:` se conserva como **declarada**. koichiro no puede leer la versión de una biblioteca a
  partir del código fuente y no finge hacerlo; el informe dice "version declared, not verified".

`--format=json` lo incluye todo (`contractPackages` con `versionDeclared`, `requires`,
`mismatched`, `unverified`, `appliesToThisBuild`), de modo que un consumidor puede decidir si
confiar en un conjunto de contratos antes de apoyarse en él.

### Publicar un conjunto de contratos

`--emit-contracts` imprime la *superficie* de contratos de lo que se haya analizado, en lugar de
comprobarlo — la forma que distribuye una biblioteca para que otra herramienta (otro verificador,
un generador de bindings, el front-end de otro lenguaje) pueda exigir a quienes la llaman los
contratos de la biblioteca sin volver a leer sus comentarios:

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

`resources` es el vocabulario alloc → free: un consumidor al que solo se le indican los
desasignadores no puede saber qué llamada le entregó la obligación en primer lugar. Y cada
contrato lleva el `status` que esta ejecución estableció para la implementación que hay detrás,
porque "un contrato está declarado" no debe poder leerse como "la implementación fue comprobada":

| `status` | qué estableció la ejecución |
|---|---|
| `declared` | no hay implementación aquí (un prototipo, o un contrato escrito desde fuera) — **no se verificó nada** |
| `unchecked` | el cuerpo está presente pero no bajo `@koichiro`: koichiro no lo comprobó |
| `red` | el cuerpo está bajo `@koichiro` y contradice sus contratos — no confíes en él |
| `green` | comprobado y limpio, apoyado en confianza (un callee contratado no cubierto, o un `@unsafe`) |
| `verified` | comprobado y limpio, y también todo su cierre contratado: sin residuo |

Publicar no es comprobar: el documento se imprime y el código de salida es 0 incluso cuando el
código tiene hallazgos. Para obtenerlos, usa una ejecución normal de `koichiro`.

## "GREEN" y "verified" son respuestas distintas

Una anotación no es una prueba, y el resultado de cobertura lo dice:

| | qué significa |
|---|---|
| `GREEN (contracted)` | las fronteras están declaradas — seguro *dados* los contratos en los que se apoya |
| `verified` | todo su cierre de dependencias contratadas está cubierto también: nada se toma por confianza |
| `trusted frontier` | los callees no cubiertos en los que se apoya actualmente un GREEN — cúbrelos para cerrarlo |
| `@unsafe vouches` | los puntos donde el autor afirmó lo que koichiro no pudo comprobar, cada uno con el código del hallazgo que suprimió |

`verified` es un subconjunto estricto de `GREEN`. Declarar un contrato sobre un callee no cubierto
lleva una función de RED a GREEN y pone ese callee en la frontera de confianza; un `@unsafe` que
realmente suprime un hallazgo mantiene la función en GREEN y fuera de `verified` para siempre, con
el punto identificado. Así, una operación que koichiro no puede verificar nunca puede leerse como
verificada porque alguien la anotó. Todo esto está en `--format=json` (`green`, `verified`,
`trustedFrontier`, `unsafeVouches`, y `flows` por punto de entrada con sus `blockers`).

```sh
koichiro --compile-commands=build/compile_commands.json src/img.c
koichiro --project=build/compile_commands.json          # the whole project, one closure
koichiro --emit-contracts src/*.c                       # publish the contract set instead
koichiro --format=json src/*.c
koichiro foo.cpp -- -Iinclude -DDEBUG
```

El documento JSON es `{ "version", "tool", "findings": [ { "file", "line",
"code", "severity", "message" } ], "coverage", "scope" }`; los códigos son estables y el orden es
determinista. Los fallos de lectura/análisis aparecen como hallazgos `PARSE_ERROR`.
`scope` indica, por cada archivo analizado, qué comprobaciones se ejecutaron en qué funciones: para cada una de
`ownership`, `bounds`, `locks`, `initialisation` y `taggedUnions`, un `mode` que es `file` (todas las funciones),
`functions` (algunas, con las demás nombradas en `unchecked`) u `off`, además de los bloques adoptados con `@koichiro`
dentro de funciones que por lo demás no se comprueban. Un archivo sin hallazgos está limpio solo dentro de ese
alcance; la salida de texto lo muestra bajo cada archivo.

## Anotaciones

Los recursos se declaran en comentarios y se referencian por un nombre con ámbito,
único en el proyecto. La obligación recae en la *asignación* (su «origen»), no en
la variable: las copias la aliasan, los punteros interiores derivan de ella, y un
`free` / move la salda. Las ramas se fusionan de forma sólida (un estado es posible
tras una unión si lo es en *cualquiera* de las vías — liberar en una sola vía deja,
por tanto, una fuga en la otra).

```c
/* @mem demo::buf { size: n, free: free, owner: p } */
char *p = malloc(n);     // alloc of demo::buf (p is the owner)
char *r = p + 16;        // interior pointer — inferred, must not be freed
consume(p);              // use
sink(p);  // @move demo::buf   — obligation transferred out; p is now moved-from
```

- **asignación**: una inicialización / asignación cuyo lado derecho es de la familia
  `malloc` o un `new` de C++ liga la obligación a la variable destino.
- **liberación**: `free(p)` o `delete` / `delete[] p` en C++.
- **interior**: `p + off` deriva un puntero interior dentro del mismo origen.
- **alias**: `q = p` hace que `q` aliase el origen de `p`.
- **copy**: `// @copy <resource>` en una asignación marca una copia *profunda* — un
  nuevo objeto propio e independiente con su propia obligación, no un mero alias.
- **move**: una llamada en una línea con `// @move` transfiere la obligación.
  En una asignación o inicialización (`y = x;  // @move`) el destino se queda con el objeto y el
  nombre `x` se abandona: usarlo después es `USE_AFTER_MOVE`.
- **unsafe**: `// @unsafe` en una línea la pone en cuarentena — allí se suprimen
  los hallazgos (asumes la responsabilidad). Un `@unsafe` que no cubre nada se
  reporta como `STALE_UNSAFE`, como un lint-disable sin usar.
- **seguridad de nulos**: `// @nullable` (o `@nonnull`) en una declaración marca si
  un puntero puede ser nulo; desreferenciar un puntero nullable sin una
  comprobación de nulo (`if (p)`, `if (p != NULL)`, `return` temprano) es
  `NULL_DEREF` — la disciplina `Option<T>`, sensible al flujo con estrechamiento
  por rama.
- **contrato frees**: `// @frees(param)` sobre una función declara que libera ese
  argumento. Los puntos de llamada tratan entonces la llamada como liberadora (así
  se compone con double-free / fuga), y se comprueba el cuerpo de la propia función
  — si no libera realmente el parámetro eso es `CONTRACT_NOT_HONORED` (intención
  declarada vs. implementación, algo que una herramienta sin anotaciones no puede
  comprobar).
- **retorno must-use**: `// @must_use` sobre una función declara que su resultado
  debe consumirse; una llamada cuyo valor se descarta (una sentencia desnuda, no
  asignada / retornada / pasada / comprobada) es `UNUSED_MUST_USE` — la disciplina
  `#[must_use]` para códigos de error ignorados y asignaciones con fuga.
- **parámetro exclusivo**: `// @unique(param)` sobre una función declara que, durante una
  llamada, ningún otro argumento alcanza el objeto al que apunta `param` (lo que promete
  `restrict` en C y ningún compilador comprueba). En cada llamada el argumento se compara con
  cada otro argumento puntero: el mismo objeto es `UNIQUE_ALIASED`, y un par que nada muestra
  distinto es `UNIQUE_UNPROVEN`. Variables distintas, miembros distintos de una misma
  estructura, asignaciones separadas hechas en el llamador y un parámetro que el propio
  llamador declara `@unique` son distintos. En el cuerpo, guardar el puntero o una copia donde
  sobreviva a la llamada es `UNIQUE_ESCAPES`.
- **devuelto tras la llamada**: `@borrows(param)` y `@unique(param)` prometen ambos que nada
  conserva el puntero una vez que la llamada ha terminado, y el cuerpo se comprueba en
  consecuencia. Guardar el puntero o una copia en una variable global, un campo o a través de
  otro puntero es `BORROW_ESCAPES` / `UNIQUE_ESCAPES`; también lo es pasarlo a una función cuyo
  parámetro no hace la misma promesa (`@borrows` o `@unique`, comprobada a su vez en el cuerpo
  de esa función). Las funciones de lectura y escritura de la biblioteca de C (`memcpy`,
  `strlen`, `printf`, …) y las funciones de liberación declaradas son conocidas.

### Vocabulario de goto (opcional — declara la intención estructurada de un goto)

Los gotos hacia adelante habituales se modelan automáticamente (sin anotación): una
escalera de limpieza hacia adelante (`if(!p) goto fail; … fail: free()`) se analiza
mediante join-merge, y se admite un goto hacia adelante que sale de un bucle/switch
hacia una etiqueta de limpieza. Un goto-bucle *hacia atrás*, un salto a una etiqueta
anidada o un goto computado siguen rechazándose (`UNSTRUCTURED_GOTO`) — sólido por
rechazo. El vocabulario opcional te permite declarar el significado estructurado de un
goto para que koichiro lo modele y verifique su forma:

- `// @goto_noreturn` sobre una etiqueta marca un término sin retorno (abort / exit
  / longjmp): una vía que lo alcanza termina, así que sus obligaciones aún en
  posesión se saldan — una vía de abort no es una fuga (suprime fugas falsas en
  vías de error-abort).
- `// @goto_finally` sobre una etiqueta marca el embudo de convergencia de la
  limpieza. Disciplina opt-in de embudo único: una salida que aún posee un recurso
  *sin* pasar por el embudo es `FINALLY_BYPASSED` (usa `goto <funnel>` para que la
  liberación ocurra allí). La completitud de la fusión en la convergencia es el
  análisis inferido habitual.
- `// @goto_backward` sobre un goto lo declara una arista de retroceso de bucle: un
  goto-bucle simple se reestructura en un do-while y se analiza con el punto fijo
  acotado (así se capturan los peligros entre iteraciones), en lugar de rechazarse.

### Límites (`@spatial`)

`// @spatial` sobre una función o a nivel de archivo activa el eje de límites para ese ámbito. Un
parámetro escalar no confiable que indexa un búfer, o que determina el tamaño de una escritura como
`memcpy`, debe tener una comprobación de límites presente en la vía — una guarda `if`, una
condición de bucle, `% n`, un clamp o una máscara — o de lo contrario es `UNVALIDATED_INDEX` /
`UNVALIDATED_SIZE`. La comprobación debe cubrir el búfer (`INAPPROPRIATE_BOUND` si está presente
pero es demasiado laxa), un índice con signo necesita además `i >= 0` (`INDEX_MAYBE_NEGATIVE`), y
la aritmética de la guarda no debe desbordarse: `i + 4 <= n` sobre un `i` sin signo no se acepta;
`n >= 4 && i <= n - 4` sí. koichiro busca la comprobación en la vía; nunca elimina ninguna.

koichiro lee un índice o una longitud como una variable más o menos una constante (`buf[i]`,
`buf[i + 1]`, `buf[i++]`, `*(p + i)`), una constante, o `x % K` / `x & K`. Cualquier otra forma —un
producto, una llamada, dos variables, una lectura anidada— no puede asociarse a ninguna
comprobación y se reporta: guarde el valor en una variable y acote esa variable. Un índice o una
longitud constantes también se comparan con el tamaño del búfer: en un búfer de tamaño variable
(`buf[0]` sobre `malloc(n * …)`) hay que mostrar que el tamaño alcanza, con una comprobación en el
camino (`if (n >= 1)`) o con un `@invariant(n >= 1)` declarado.

- `// @counted_by(<buf>: <len>)` sobre una función da su tamaño a un parámetro puntero, también
  como campo (`b->buf: b->cap`) o como máscara de búfer circular (`b->mask + 1`).
- `// @invariant(<field> <rel> <size>)` declara un invariante de estructura de datos (por ejemplo
  `parser->toknext <= num_tokens`). El campo queda entonces protegido: cada escritura en él necesita
  `// @maintains(...)`, que koichiro verifica (`UNGUARDED_INVARIANT_WRITE`,
  `INVARIANT_NOT_MAINTAINED`), y un índice acotado por el campo queda cubierto a través de la relación.
- `// @invariant(<param> >= <K>)` o `// @invariant(<param> <rel> <param>)` encima de una función
  declara lo que su cuerpo supone de sus parámetros (`@invariant(n >= 2)`,
  `@invariant(next <= num)`). koichiro lo verifica en cada llamada dentro de código `@spatial`: hay
  que mostrar que los argumentos lo cumplen —con una comprobación en el camino, con constantes o
  con el invariante declarado del llamador—; si no, la llamada es `INVARIANT_NOT_MAINTAINED`.

### Referencias a almacenamiento gestionado (`@refcheck`)

- `// @refcheck` sobre una función o a nivel de archivo: una variable local que guarda un puntero,
  una referencia, un iterador o una vista dentro de almacenamiento que gestiona otro objeto
  (`p = buf->data`, `&v[0]`, `v.begin()`, `s.c_str()`) se sigue a lo largo de cada camino. Usarla
  tras una llamada que pudo reasignar o liberar ese almacenamiento es `REF_INVALIDATED` cuando la
  llamada lo declara o se sabe que lo hace (`realloc`, `free`, los métodos de los contenedores
  estándar), y `REF_UNPROVEN` cuando la llamada recibe un puntero o una referencia modificable al
  objeto y no declara nada. Vuelva a tomar el puntero después de la llamada.
- Qué se sigue: variables puntero, referencia e iterador; un valor de estructura o clase con un
  miembro puntero (una porción, un cursor — el resultado de una función, o una copia); vistas (`string_view`, `span`), también
  cuando se construyen a partir de sus partes; un puntero guardado en un miembro de una estructura
  local o en un arreglo local (cada miembro y cada elemento por separado; un elemento alcanzado con un
  índice no constante puede ser cualquiera de ellos); y
  las clausuras — una lambda guarda una copia de lo que captura por valor, lee lo que captura por
  referencia cuando su cuerpo se ejecuta, y su cuerpo se lee dondequiera que se use la clausura.
- `// @invalidates(...)` sobre una función declara lo que puede reasignar o liberar: parámetros
  (`this` para un método) y variables globales por su nombre, sin nada entre los paréntesis si no
  hay nada (`invalidates:` en un bloque `@contract` para una biblioteca). La declaración es
  completa — la función no se lo hace a nada más — y su cuerpo se comprueba contra ella: liberar
  o reasignar algo que no nombra, o llamar a una función que puede hacerlo, es
  `REF_NOT_PRESERVED`. `// @preserves(param)` dice lo mismo de un parámetro. Una función del
  programa que no declara nada puede reasignar cualquier almacenamiento detrás de un puntero, se
  le pase o no (a través de una variable global, o de otro puntero al mismo objeto); un puntero
  conservado a través de su llamada es `REF_UNPROVEN`. Un parámetro `const` no es una promesa.
  Las funciones de la biblioteca de C son conocidas.
- Un objeto que se reasigna puede ser aquel dentro del cual apunta otro puntero: en
  `f(struct Buf *a, struct Buf *b)`, un puntero dentro de `a` no es seguro a través de una
  llamada que reasigna `b`, ni de una que reasigna aquello a lo que apunta una variable global.
  `// @distinct(a, b)` sobre la función declara que los parámetros y variables globales nombrados
  son objetos distintos, y cada llamada se comprueba: el mismo objeto pasado para dos de ellos
  es `DISTINCT_ALIASED`, un par del que nada muestra que difiera es `DISTINCT_UNPROVEN`. El
  almacenamiento que pertenece solo a la función — un arreglo local, un contenedor local — queda
  fuera del alcance de toda función llamada.
- `// @returns_into(param)` sobre una función declara que su resultado apunta dentro de
  almacenamiento alcanzado a través de `param`; la copia del llamador se sigue entonces como un
  puntero leído del objeto (`// @returns_into()`: dentro de ninguno de sus argumentos;
  `returns_into:` en un bloque `@contract`). Una función que devuelve tal puntero sin declararlo
  es `REF_RETURN_UNDECLARED`. El resultado de una función que no declara nada puede apuntar
  dentro de lo que guarda cualquier argumento puntero: usarlo después de que ese argumento quede
  invalidado es `REF_UNPROVEN`. De `strchr`, `memcpy` y similares se sabe que devuelven un
  puntero dentro del bloque de su argumento.

### Conteo de referencias (`@refcounted`)

Cómo se gestiona la memoria lo decide el programa; koichiro comprueba que la disciplina elegida se
cumple. Un tipo cuyos objetos se comparten contando referencias se declara una vez, junto al
tipo:

```c
// @refcounted Buf { count: refs, retain: buf_retain, release: buf_release }
typedef struct Buf { int refs; int len; } Buf;

// @owns
Buf *buf_new(int len);          /* quien llama recibe una participación */
void buf_retain(Buf *b);        /* toma una más */
// @frees(b)
void buf_release(Buf *b);       /* devuelve una; libera al llegar a cero */
```

Cada poseedor de un puntero tiene una *participación*. koichiro sigue, por cada camino de cada
función, las participaciones que esa función tiene:

- Una participación se toma con la función de retención, al recibir el resultado de una función
  `@owns`, o al llegar en un parámetro declarado `@frees` / `@moves`. Se cede con la función de
  liberación, al guardar el puntero (el lugar pasa a tener la participación), al entregarlo a
  un parámetro `@frees` / `@moves`, o al devolverlo desde una función `@owns`. Cualquier otro
  parámetro es prestado: la participación de quien llama mantiene vivo el objeto durante la
  llamada.
- Ceder una participación que la función no tiene es `COUNT_OVER_RELEASE` (`COUNT_NO_SHARE`
  cuando se guarda, se entrega o se devuelve); una que sigue en su poder al salir es
  `COUNT_LEAK`; usar el objeto cuando nada conocido lo mantiene vivo es
  `COUNT_USE_AFTER_RELEASE`. Un puntero leído del almacenamiento no trae participación: puede
  usarse hasta la siguiente llamada que pudiera liberar la almacenada, y pasarse a otra función
  solo después de tomar una.
- Un puntero guardado conserva su participación: asignar sobre uno que aún puede contener un
  puntero es `COUNT_SLOT_OVERWRITTEN`, dejarlo ahí tras liberarlo es `COUNT_SLOT_DANGLING`.
  Leer el puntero antiguo en una variable local antes de reemplazarlo, y
  `dst = src; src = NULL;`, son movimientos y se siguen como tales.
  Liberar el almacenamiento donde se guarda un puntero — `free(h)` con `h->buf` todavía en su
  sitio — pierde la participación del mismo modo y es `COUNT_LEAK`: libere antes cada puntero.
  Los elementos de un array o de una tabla cuentan como liberados cuando un bucle los liberó uno
  a uno; koichiro no comprueba que el bucle alcance todos los elementos. En C++ vale lo mismo
  para `delete` y `delete[]`; una clase que declara su propio destructor libera allí sus
  miembros, y es el destructor el que se comprueba.
- Las funciones de retención y de liberación se comprueban contra la declaración: exactamente
  un incremento (`COUNT_RETAIN_MISMATCH`), exactamente un decremento, y el objeto liberado
  exactamente donde la cuenta decrementada resulta ser cero (`COUNT_RELEASE_MISMATCH`). La
  función que asigna un objeto fija su primera cuenta; cualquier otra escritura del contador es
  `COUNT_DIRECT_WRITE`, y liberar directamente un objeto compartido es `COUNT_DIRECT_FREE`.
  `destroy: f` en la declaración nombra un auxiliar al que la función de liberación entrega el
  objeto al llegar a cero.
- Se leen contadores simples y atómicos (`atomic_fetch_add` / `atomic_fetch_sub`, los builtins
  `__atomic_*` y `__sync_*`); también las funciones miembro de C++ (`p->AddRef()`,
  `delete this`), donde un objeto creado con `new` empieza con la cuenta que le da su clase.
- Lo que la comprobación no puede seguir es `COUNT_UNPROVEN`, nunca se supone inocuo: un puntero
  contado pasado a una función sin cuerpo y sin contrato, su dirección tomada, un poseedor
  copiado entero (`*dst = *src`, `memcpy`), un `goto` hacia atrás.

### Inicialización (`@initcheck`) y uniones etiquetadas (`@typecheck`)

- `// @initcheck` sobre una función o a nivel de archivo: una variable local escalar o puntero
  declarada sin inicializador debe asignarse en todas las vías antes de leerse; de lo contrario,
  `USE_OF_UNINITIALIZED`.
- `// @typecheck` más `// @variant(<member>: <tag> == <value>)` por cada miembro de la unión: usar
  un miembro en una vía donde su etiqueta no está demostrada (`if (n->tag == 1)`, o `case 1:` sobre
  la etiqueta) es `TYPE_CONFUSION`.

### C++

`// @raii` (o `// @raii(Name)`) marca una clase cuyo destructor libera lo que posee, y koichiro
comprueba que el destructor lo haga: un miembro reservado en un constructor, en su lista de
inicialización o por un inicializador de miembro por defecto, y que no libera un destructor propio de
la clase (no escribir ninguno, o `= default`, deja el del compilador, que no libera nada), es un
`LEAK`. Un destructor cuya clase tiene un constructor definido en otro archivo es
`RAII_CONSTRUCTOR_ELSEWHERE`: lo que hay que liberar no está a la vista. Copiar una clase así sin sus propias operaciones de copia es
`MISSING_COPY_CONTROL`, y un `operator=` que libera antes de leer su origen es
`SELF_ASSIGN_UNSAFE`. Eliminar un objeto derivado a través de una clase base sin destructor
virtual es `DELETE_NONVIRTUAL_BASE`. Se modelan `std::unique_ptr` / `std::shared_ptr`, `std::move`, `.get()` /
`.release()` / `.reset()`, las lambdas y las vías de excepción (`LEAK_ON_THROW`, `try` / `catch`,
`noexcept` / `// @nothrow`). El lenguaje no define qué contiene un objeto de una clase del que se ha movido, así que leerlo
—un `std::string`, un contenedor, una clase del programa— antes de volver a asignarlo es
`USE_AFTER_MOVE` (para las clases de la biblioteca estándar también cuenta `clear()`). Una clase
que define el estado en que queda lo declara con `// @valid_after_move` (o
`// @valid_after_move(Name)`), y koichiro lo comprueba contra el constructor de movimiento y la
asignación por movimiento de la clase: una declaración que no puede establecerse no tiene efecto,
y `VALID_AFTER_MOVE_NOT_ESTABLISHED` indica por qué. Los datos simples conservan su valor y no se
siguen. La referencia completa la sirve el servidor MCP como
`koichiro://annotations` ([fuente](mcp/src/annotations.ts)).

### Saltos no locales (`setjmp` / `longjmp`)

`longjmp` sale de una función sin ejecutar nada de lo que sigue: ni código de limpieza ni, en C++,
destructores. koichiro trata una llamada a `longjmp` / `siglongjmp` como una salida así, y una llamada
a una función declarada `// @longjmps` como una salida posible:

- un propietario crudo aún retenido ahí es `LEAK_ON_LONGJMP`;
- en C++, un objeto en ámbito con un destructor no trivial es `LONGJMP_SKIPS_DESTRUCTOR` (C++ hace
  de ese salto un comportamiento indefinido). Si un destructor es trivial se le pregunta a clang:
  `std::string` se reporta y `std::array<int, 3>` no;
- una función que puede llegar a un longjmp, directamente o a través de un callee `@longjmps`, sin
  declarar ella misma `@longjmps` es `UNDECLARED_LONGJMP`, de modo que la declaración sube hasta
  cada llamador.

Una función de biblioteca que no puede editar se declara por nombre en una cabecera overlay:
`// @longjmps(png_error)` o `// @contract png_error { longjmps }`.

Un `if` o un `switch` cuya condición entera es un setjmp es donde aterriza un longjmp a `b`:
`if (setjmp(b))`, `!setjmp(b)`, `setjmp(b) == 0` / `!= 0` o `switch (setjmp(b))`, donde el case 0
es el primer retorno y los demás casos son donde aterriza un salto. Puede estar a cualquier
profundidad de la función. Cada llamada que puede saltar a `b` es un camino hacia el código donde
aterriza, y koichiro analiza ese código, y lo que lo sigue, desde todos esos caminos: una liberación
que no cuadra en alguno de ellos se reporta como en cualquier otro camino, por ejemplo un
`DOUBLE_FREE` cuando el salto llega después de liberar la memoria. Un salto vuelve a un setjmp que
se ejecutó antes que él: más arriba en el código, o más abajo dentro de un bucle que rodea a ambos.
Cuando no hay ninguno que se haya ejecutado con certeza (uno dentro de un bloque `if`, o la primera
iteración de un bucle), el salto también puede salir de la función, y se comprueba además como
salida. Si un salto va a `b` se lee de su jmp_buf declarado, escrito como una expresión en la que
`$N` o un nombre de parámetro representa el argumento de la llamada:

```c
/* @contract png_error { longjmps: png_jmpbuf($1) } */   // en una cabecera overlay
// @longjmps_to(parse_fail)                               // en línea, sobre una declaración
```

Un salto a otro búfer sale de la función; un salto cuyo búfer no está declarado es
`UNKNOWN_LONGJMP_TARGET`, y un búfer declarado al que el cuerpo no salta es
`LONGJMP_TARGET_MISMATCH`. Una variable local no `volatile`, modificada entre el setjmp y el salto
y leída después en un camino que recorre el salto —en la rama de aterrizaje o tras ella— antes de
volver a asignarse, es `SETJMP_CLOBBERED`: su valor ahí es indeterminado. Un setjmp en
cualquier otra forma (una sentencia de expresión, la condición de un bucle, una asignación o
dentro de un bloque `try`) es `UNSUPPORTED_SETJMP`.

### Anotaciones de concurrencia (verificadas bajo `@threadsafe`, consultivas fuera de él)

En un ámbito `@threadsafe` (función o archivo) estas se **verifican**, con default-red, mediante la
pasada de typestate de lock retenido:

- `// @guarded_by(<field>: <lock>)` (en una función) o `// @guarded_by(<lock>)` (en un miembro de
  struct): un acceso sin el lock demostrablemente retenido es `UNGUARDED_ACCESS`; tomar la dirección
  del campo protegido es `GUARDED_ESCAPE`.
- Un campo de una estructura que también contiene un lock, sin ninguna declaración, es
  `UNDECLARED_SHARED_FIELD`. Declárelo `@guarded_by`, o `// @set_once` si se escribe antes de
  compartir el objeto y después solo se lee (una escritura posterior es `SET_ONCE_WRITTEN`). Los
  locks, variables de condición, atómicos y campos `const` no la necesitan.
- `// @unshared(<parámetro>)` en una función: ningún otro hilo puede alcanzar ese objeto durante la
  llamada (se está creando o destruyendo), así que sus campos no necesitan lock. Se comprueba a
  quienes la llaman: con un objeto quizá compartido la llamada es `NOT_UNSHARED`. Nada se da por
  cierto: un objeto creado por quien llama es suyo hasta que se guarda o se da a un hilo, y de nuevo
  cuando todos esos hilos se han unido (`pthread_create` / `pthread_join`, también con un array de
  hilos).
- Una variable local usada, o abandonada por un `return`, mientras un hilo que recibió su dirección
  puede seguir en ejecución es `LENT_TO_THREAD`.
- Una estructura sin lock, o una variable que todo hilo puede alcanzar, sin declaración es
  `UNDECLARED_SHARED_DATA`, una vez por tipo y función. Ponga el código que la usa bajo un lock entre
  `// @lock_start(<nombre>: <lock>)` y `// @lock_end(<nombre>)`: lo que usa queda declarado como
  protegido por ese lock, ahí y en el resto del archivo. Los archivos analizados juntos se comparan:
  otros nombres para los mismos datos, u otro lock para el mismo nombre, es `LOCK_SECTION_MISMATCH`.
  Sin nombre: `// @lock_start(<lock>)` … `// @lock_end(<lock>)`.
- `// @confined` en una estructura o variable así: un solo hilo a la vez la usa. `CONFINED_SHARED` si
  un objeto se usa mientras un hilo lo tiene o tras guardarlo para otros, o si las llamadas muestran
  que más de un hilo alcanza la variable. `// @confined(<Nombre>)` nombra una estructura que no puede
  anotar.
- Un puntero simple (`int *p`) está tan protegido como aquello de donde se tomó: de un campo
  `@guarded_by` necesita el mismo lock, de un campo `@set_once` solo puede leerse. El lock de
  `@guarded_by` también puede ser global o una `@lock_class`.
- equilibrio de locks: `LOCK_LEAKED` / `DOUBLE_LOCK` / `UNLOCK_WITHOUT_LOCK` / `LOCK_NOT_FOLLOWED`.
- `// @acquires(<lock>)` / `// @releases(<lock>)`: se verifican en el cuerpo (`LOCK_NOT_ACQUIRED`)
  y se consumen en los puntos de llamada; `// @requires_lock(<lock>)` en un callee:
  `REQUIRED_LOCK_NOT_HELD`.
- `// @lock_order(<a> < <b>)`: `LOCK_ORDER_VIOLATION` (deadlock AB-BA — una garantía que Rust no
  ofrece); las declaraciones en conflicto son `LOCK_ORDER_CONFLICT`. `// @lock_class(<X>)` nombra la
  identidad de un lock para que los órdenes y los contratos coincidan entre funciones y archivos; dos
  instancias de una misma clase necesitan un orden canónico (`SAME_CLASS_NO_ORDER`).
- `// @calls(<fn>, ...)` en un puntero a función: sus destinos declarados; una llamada indirecta no
  declarada bajo un lock es `UNDECLARED_INDIRECT_CALL`, y una asignación fuera del conjunto,
  `UNDECLARED_FN_TARGET`.

Fuera de un ámbito `@threadsafe`, koichiro las analiza y las emite con `severity: "advisory"`
(`GUARDED_BY`, `REQUIRES_LOCK`, `ACQUIRES`, `RELEASES`, `LOCK_ORDER`); **los hallazgos consultivos
nunca bloquean la build** — son directivas para un revisor humano/IA. `// @llm <freeform>`
→ `LLM_REVIEW` es una instrucción de texto libre que indica al revisor qué comprobar.

### Mini-formato (fixtures del motor)

```
@mem <scoped::name> { size: <id>, free: <id>, owner: <id> }
alloc <var> <resource> | copy <dst> <src> | interior <dst> <src> <off>
use <var> | free <var> | move <var> | if / else / endif
```

## Detectado hoy

Deterministas (`error` / `warning`): `DOUBLE_FREE`, `USE_AFTER_FREE`,
`USE_AFTER_MOVE`, `LEAK`, `FREE_INTERIOR`, `MOVE_INTERIOR`, `FREE_AFTER_MOVE`,
`MOVE_AFTER_FREE`, `DOUBLE_MOVE`, `WRONG_DEALLOCATOR`, `NULL_DEREF` (de un puntero
posiblemente nulo y — indicado por separado — de uno que koichiro sabe que ES nulo:
`free(p); p = NULL; *p`, o una lectura tras una liberación declarada que devuelve NULL),
`CONTRACT_NOT_HONORED`, `OWNED_RETURN_UNPROVEN`, `UNUSED_MUST_USE`, `DANGLING_RETURN` (retorno de un puntero
a un local / un puntero ya liberado), `BORROW_FREED` (un objeto `@borrows` / de
arena liberado individualmente), `BORROW_OUTLIVES_OWNER` (uso después de que el
propietario / la arena haya desaparecido), `UNCONTRACTED_ESCAPE` /
`UNCONTRACTED_RELEASE` (un puntero propio cruza una frontera de callee / liberación
que no declara ningún contrato de propiedad — la disciplina default-red),
`UNSTRUCTURED_GOTO` (un goto hacia atrás / anidado / computado que koichiro se niega a
modelar), `LOOP_FIXPOINT_LIMIT` (un bucle cuyo análisis no converge dentro de su límite de
iteraciones, rechazado en lugar de juzgado con una vista incompleta),
`LEAK_ON_THROW` (C++: un propietario crudo aún retenido donde un callee sin garantía de
nothrow — o un `new` simple — puede desenrollar; los propietarios RAII están exentos,
`noexcept` / `@nothrow` / `-fno-exceptions` son las pruebas; dentro de un `try` las salidas
por desenrollado llegan a los manejadores, que se comprueban desde su unión),
`LEAK_ON_LONGJMP` / `LONGJMP_SKIPS_DESTRUCTOR` / `UNDECLARED_LONGJMP` (un propietario crudo, o en C++
un objeto con destructor no trivial, aún en ámbito donde una llamada puede hacer `longjmp`; una
función que puede llegar a un longjmp sin declarar `@longjmps`), `UNKNOWN_LONGJMP_TARGET` / `LONGJMP_TARGET_MISMATCH` (un salto cuyo jmp_buf no está declarado, o
no es el declarado), `SETJMP_CLOBBERED` (una variable local no volatile leída donde aterriza un
longjmp), `UNSUPPORTED_SETJMP` (un `setjmp` en una forma que koichiro no modela),
`FINALLY_BYPASSED` (una salida con posesión que evita un embudo `@goto_finally` declarado),
`BORROW_ESCAPES` (el cuerpo guarda un puntero `@borrows`, o lo pasa a una función que podría
hacerlo),
`DISTINCT_ALIASED` / `DISTINCT_UNPROVEN` (objetos declarados `@distinct` que son, o pueden ser,
el mismo),
`COUNT_OVER_RELEASE` / `COUNT_NO_SHARE` / `COUNT_LEAK` / `COUNT_USE_AFTER_RELEASE` / `COUNT_SLOT_OVERWRITTEN` /
`COUNT_SLOT_DANGLING` / `COUNT_DIRECT_WRITE` / `COUNT_DIRECT_FREE` / `COUNT_RETAIN_MISMATCH` /
`COUNT_RELEASE_MISMATCH` / `COUNT_UNPROVEN` (las participaciones de un tipo declarado `@refcounted`),
`UNIQUE_ALIASED` / `UNIQUE_UNPROVEN` / `UNIQUE_ESCAPES` (un parámetro `@unique` que otro argumento
alcanza, o que el cuerpo conserva),
`FREE_NONHEAP` (un `free` de un puntero a la pila u otro almacenamiento no heap), `BORROW_MOVED` /
`UNCONTRACTED_MOVE` (un move fuera de un préstamo, o hacia un callee que no declara recepción),
`REALLOC_UNVERIFIED` / `REALLOC_SELF_REASSIGN` (un `realloc` cuyo resultado no se resuelve antes
del uso, o cuyo único handle se sobrescribe), `MISSING_COPY_CONTROL` / `SELF_ASSIGN_UNSAFE` / `DELETE_NONVIRTUAL_BASE` / `RAII_CONSTRUCTOR_ELSEWHERE` (C++),
`UNSUPPORTED_CONSTRUCT` (una asignación o liberación en una construcción que koichiro no modela,
rechazada en lugar de descartada), más las comprobaciones de higiene `UNKNOWN_RESOURCE` /
`STALE_UNSAFE`. Bajo los ejes opcionales: `UNVALIDATED_INDEX`, `UNVALIDATED_SIZE`,
`INAPPROPRIATE_BOUND`, `INDEX_MAYBE_NEGATIVE`, `UNGUARDED_INVARIANT_WRITE`,
`INVARIANT_NOT_MAINTAINED` (`@spatial`), `USE_OF_UNINITIALIZED` (`@initcheck`), `REF_INVALIDATED`, `REF_UNPROVEN`, `REF_RETURN_UNDECLARED`, `REF_RETURN_UNPROVEN`, `REF_NOT_PRESERVED` (`@refcheck`), `TYPE_CONFUSION`
(`@typecheck`), y `UNGUARDED_ACCESS`, `GUARDED_ESCAPE`, `UNDECLARED_SHARED_FIELD`, `SET_ONCE_WRITTEN`, `UNDECLARED_SHARED_DATA`, `CONFINED_SHARED`, `NOT_UNSHARED`, `LENT_TO_THREAD`, `LOCK_SECTION_MISMATCH`, `LOCK_LEAKED`, `DOUBLE_LOCK`,
`UNLOCK_WITHOUT_LOCK`, `LOCK_NOT_ACQUIRED`, `REQUIRED_LOCK_NOT_HELD`, `LOCK_ORDER_VIOLATION`,
`SAME_CLASS_NO_ORDER`, `UNDECLARED_INDIRECT_CALL`, `UNDECLARED_FN_TARGET`, `FN_TARGET_UNPROVEN`, `FN_TARGETS_NOT_KEPT` (`@threadsafe`). Los
bucles (`for`/`while`/`do` y los goto-bucles declarados) se analizan mediante un **punto fijo
acotado** hasta la convergencia, de modo que se capturan los peligros entre iteraciones;
`break`/`continue` y las escaleras de limpieza con goto hacia adelante se modelan; las fugas se
comprueban en cada salida de función.

Consultivos (severidad `advisory`, nunca bloquean — para la capa de revisión): `GUARDED_BY`,
`REQUIRES_LOCK`, `ACQUIRES`, `RELEASES`, `LOCK_ORDER`, `LOCK_ORDER_CONFLICT`,
`LLM_REVIEW`, `ESCAPE_UNCHECKED` (propiedad almacenada en un campo que koichiro no
rastrea — la frontera se expone, no se descarta en silencio), `POSSIBLE_DOUBLE_FREE` /
`POSSIBLE_USE_AFTER_FREE` (un callee sin contratar cuyo cuerpo visible libera el
argumento — una pista hasta que se declara `@frees`, que lo confirma), `CONTRACT_UNBOUND` (un
contrato que nombra un parámetro que la firma no tiene), y `UNKNOWN_VAR`
(koichiro no tiene ningún origen registrado para un handle en ese punto, así que allí no se
comprueba nada — un cable trampa sobre la contabilidad interna de koichiro, nunca una afirmación
sobre el código).

## Demostrado: `unsafe` en Rust → verificado, sin `@unsafe`, en koichiro

Una lista doblemente enlazada con retro-referencias (`prev` *y* `next`) necesita
punteros crudos `unsafe` en Rust seguro (o `Rc<RefCell<…>>`/`Weak`, que se
comprueban en *tiempo de ejecución*): el borrow checker no puede expresar la
propiedad compartida y cíclica de los enlaces — la propia `LinkedList` estándar
está construida con `unsafe`.

La misma estructura bajo la disciplina `@arena` de koichiro ([`demo/dll.c`](demo/dll.c))
se verifica **segura en memoria sin ningún `@unsafe`**:

```
$ koichiro demo/dll.c
demo/dll.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

Cada nodo vive en la arena, los punteros cíclicos `prev`/`next` comparten el tiempo
de vida de la arena, ningún nodo se libera individualmente, y nada se usa después de
destruir la región — todo comprobado estáticamente, en todas las vías. Donde el Rust
seguro fuerza `unsafe` para *expresar* las referencias cíclicas, koichiro las *verifica*
bajo una disciplina declarada y comprobada.

**Alcance honesto.** Esto es seguridad de memoria (sin use-after-free / double-free /
fuga / use-after-region-free / liberación individual) bajo la disciplina `@arena`
*declarada* — **no** la garantía completa de Rust: no impone aliasing-XOR-mutación
(`&mut`) ni ausencia de carreras de datos, y la arena cambia memoria (toda la región
se libera de una vez) por la simplicidad. La afirmación es estrecha y real: koichiro
puede *albergar una disciplina* (propiedad por región) bajo la cual este patrón es
comprobable estáticamente, donde un lenguaje de modelo único debe recurrir a
`unsafe`. Compárese con [`demo/vec.c`](demo/vec.c) (un equivalente de `Vec<i32>`):
un `malloc` manual almacenado en un campo de struct se verifica limpio pero levanta
una **advertencia consultiva** `ESCAPE_UNCHECKED` — la propiedad del campo se señala
honestamente como no comprobada, no se pasa en silencio.

## Asignado en un lado, liberado en el otro

La forma de liberar un objeto tiene que corresponder a la forma en que se asignó, también cuando
ambas cosas ocurren en archivos o lenguajes distintos. Una familia nombra las funciones que
producen el recurso y las liberaciones que acepta; cuando una de esas funciones está definida en
un archivo de la misma ejecución, koichiro sabe qué devuelve realmente, y qué llama realmente una
función que libera, y compara la declaración con ello:

```cpp
// lib.c asigna con malloc:   /* @owns */ int *make_node(void) { … malloc … }
// @allocator node { alloc: make_node, free: delete }
```

```
user.cpp:7: error: 'node' is declared released with 'delete', but 'make_node' (lib.c:7) returns memory that is released with 'free' — releasing it any other way is undefined behaviour [DEALLOCATOR_MISMATCH]
```

Lo mismo vale en sentido contrario —un objeto que un archivo C++ crea con `new`, declarado como
liberado con `free` en otro lugar— y dentro de un solo archivo (`alloc: malloc, free: delete`).
Una liberación que pasa por envoltorios se sigue hasta el final (`retire_node` llama a
`drop_node`, que llama a `free`). Una liberación que ningún archivo analizado define no puede
compararse, y no se informa nada sobre ella.

## Un asignador, muchos destructores tipados

Los proyectos reales asignan con un envoltorio genérico y liberan mediante destructores tipados
construidos sobre él. Por eso `free:` / `free_returns_null:` aceptan varios nombres de liberación —
todos ellos liberaciones válidas de la familia, y cualquier otra sigue siendo `WRONG_DEALLOCATOR` —
y `frees_fields:` registra que ese destructor libera también los campos propios del objeto:

```c
// @allocator magick::mem { alloc: AcquireQuantumMemory AcquireKernelInfo …,
//                          free_returns_null: RelinquishMagickMemory DestroyKernelInfo …,
//                          frees_fields: DestroyKernelInfo … }
```

Liberar un contenedor mientras un campo aún posee algo es un `LEAK` por defecto — correcto para un
`free(s)` simple, incorrecto para un destructor que existe para liberar el grafo, así que es la
declaración la que lo autoriza, y una liberación no declarada sigue en RED.

Declarar los pares en ImageMagick AUMENTA el recuento (689 → 729 en los 95 archivos), lo cual es el
cierre extendiéndose hacia fuera y no una regresión: una llamada `DestroyKernelInfo(kernel)` era
antes una frontera sin contrato — koichiro no podía ver que allí ocurría una liberación, así que nada
a través de ella se comprobaba — y ahora es una liberación que comprueba, lo que a su vez plantea
quién posee el objeto. También encontró una fuga real: `OrderedDitherImage` (threshold.c) retorna
ante un fallo de `SetImageStorageClass` sin el `DestroyThresholdMap` que realizan todas las demás
salidas.

*Medido en septiembre de 2026 sobre ImageMagick 7.1.2-27 con koichiro tal como era entonces; las versiones posteriores de koichiro dan totales distintos.*

## Contratar código que quizá no puedas editar

Cada contrato anterior tiene que situarse sobre una declaración — y un proyecto de terceros no
ofrece dónde ponerlo. `@contract` nombra en cambio la función, de modo que todo el vocabulario
funciona desde una cabecera overlay incluida a la fuerza y compuesta solo de comentarios:

```c
// @contract qsort            { borrows: $1 }
// @contract DestroyKernelInfo { frees: $1 }
// @contract AddValueToSplayTree { borrows: $1, moves: $2 $3 }
```

Los parámetros se nombran por POSICIÓN (`$1`, empezando en 1) además de por nombre, que suele ser
lo necesario: las cabeceras de C declaran a menudo los parámetros sin nombre, y los puntos de
llamada que necesitan el contrato solo ven el prototipo.

Es el mismo contrato, resuelto mediante la misma vinculación — así que se **comprueba, no se
confía en él**. Una declaración `frees:` sobre una función cuyo cuerpo está en la unidad de
traducción se verifica frente a ese cuerpo (`CONTRACT_NOT_HONORED` si no libera); liberar un
parámetro declarado `borrows:` es `BORROW_FREED`; y declarar un préstamo deja al llamador todavía
debiendo la liberación, de modo que un puntero entregado y nunca liberado se convierte en un `LEAK`
visible en lugar de una frontera indecidible. Un contrato que nombra un parámetro que la firma no
tiene no vincula nada — la frontera sigue en RED, la dirección segura, con un consultivo
`CONTRACT_UNBOUND` que explica por qué.

En MagickCore de ImageMagick (95 archivos, su propia línea de compilación), diez declaraciones
`borrows` en
[`demo/imagemagick/koichiro_magick_api.h`](demo/imagemagick/koichiro_magick_api.h) llevan los hallazgos
de 657 a 626 y `UNCONTRACTED_ESCAPE` de 249 a 216 — y sacan a la luz dos `LEAK` nuevos, que es el
mecanismo funcionando: una frontera declarada es una frontera decidible. Para una *factoría*,
prefiere `@allocator` — añadir el nombre a la lista `alloc:` de una familia también nombra el
recurso y su desasignador, de modo que las fugas y `WRONG_DEALLOCATOR` también se comprueban (eso
solo eliminó 16 de las 26 liberaciones sin contrato de xml-tree.c).

*Medido en septiembre de 2026 sobre ImageMagick 7.1.2-27 con koichiro tal como era entonces; las versiones posteriores de koichiro dan totales distintos.*

## Listas intrusivas: declara el enlace, declara el vaciado

La otra lista de C — nodos en el heap, encadenados mediante un campo, liberados uno a uno — no es
una arena, y es donde se nota el modelo de recursos por punto de asignación de koichiro. Cada nodo
procede de un único `malloc`, así que koichiro veía un recurso donde el programa tiene una cadena de
objetos: una liberación durante un recorrido se leía como la liberación de «el» recurso, y el
paso siguiente como un uso tras liberar.

Dos declaraciones hacen comprobable la cadena, y ninguna se toma por confianza:

```c
/* @mem t::n { free: free, owner: cur, link: next } */   /* per resource… */
// @list Cluster { link: next }                           /* …or per record TYPE */

/* @drains(head) */
for (cur = head; cur != NULL; cur = nxt) { nxt = cur->next; free(cur); }
```

`link:` dice que el recurso es un NODO de una colección encadenada mediante ese campo, de modo que
un recorrido es otro elemento y no un puntero que koichiro no puede situar, y una liberación durante
el recorrido elimina un ELEMENTO. `@drains(head)` dice que un bucle libera todos los elementos — y
koichiro lo comprueba: un bucle que no libera nada es `CONTRACT_NOT_HONORED`, una colección que nada
vacía es un `LEAK`, `free(cur); cur = cur->next;` es un `USE_AFTER_FREE`, liberar un cursor dos
veces antes de que avance es un `DOUBLE_FREE`, y todo cursor queda colgante una vez vaciada la
colección.

[`demo/list.c`](demo/list.c) es todo esto en 30 líneas — construir, recorrer, vaciar — y se
verifica limpio:

```
$ koichiro demo/list.c
demo/list.c: ok — no findings from the checks that ran
  checked: ownership; not checked: bounds, locks, initialisation, tagged unions
```

La forma por TIPO alcanza código que koichiro no puede editar. La lista de clusters de ImageMagick se
recorre en nueve funciones de `MagickCore/segment.c`; una sola línea de comentario en un overlay
incluido a la fuerza
([`demo/imagemagick/koichiro_magick_lists.h`](demo/imagemagick/koichiro_magick_lists.h)) lleva ese
archivo de 83 hallazgos a 14, con la desaparición de los 54 `USE_AFTER_FREE` y los 4
`DOUBLE_FREE`. Lo que una cabecera no puede decir es qué bucle vacía la lista — eso es un hecho
sobre una sentencia — así que esas colecciones siguen en RED hasta que el vaciado se declara en el
bucle. Esa es la pregunta que koichiro debe plantear, no una que pueda responder desde fuera del
archivo.

*Medido en septiembre de 2026 sobre ImageMagick 7.1.2-27 con koichiro tal como era entonces; las versiones posteriores de koichiro dan totales distintos.*

## Verificación configurada de bajo nivel (`--safety`)

Algunas propiedades del código de bajo nivel no están en absoluto en el código fuente: qué
funciones se ejecutan en una interrupción, qué puede hacer la API de un dispositivo, cuánta pila
usa una build, a qué memoria puede acceder un motor DMA. `--safety=project.json` las toma de un
archivo de proyecto y de archivos de contratos, y comprueba el código fuente frente a ellas:

```sh
koichiro --format=json --safety=demo/safety/project.json
```

Un perfil puede prohibir la asignación en el heap, el bloqueo, la espera y la recursión, y lo que sale
del programa: `network`, `process` (iniciar otro programa), `file_write` y `output`. Las funciones
habituales de la biblioteca de C son conocidas; `fopen(path, "r")` no escribe nada, `fopen(path, mode)`
no queda decidido y no pasa.

| propiedad | documento |
|---|---|
| efectos prohibidos en un cierre de llamadas (asignación, bloqueo, espera, recursión), por bloque o función | [efectos](docs/configured_effects.md), [recursión](docs/configured_recursion.md), [efectos por estado](docs/configured_state_effects.md) |
| máquinas de estados de recursos (orden de operaciones, estados finales, resultados según el valor de retorno) | [protocolos](docs/configured_protocols.md), [resultados](docs/configured_protocol_results.md), [bloques](docs/configured_protocol_blocks.md), [fronteras de función](docs/configured_function_boundaries.md) |
| búferes prestados a operaciones asíncronas (sin modificación, liberación ni reutilización antes de completarse) | [préstamos asíncronos](docs/configured_async_borrows.md), [capacidad](docs/configured_borrow_capacity.md), [alineación](docs/configured_borrow_alignment.md), [marcas de búfer](docs/configured_buffer_marks.md), [almacenamiento de solo lectura](docs/configured_storage_permissions.md) |
| contextos de ejecución (interrupción, hilo) y las API que permite cada uno | [contextos](docs/configured_contexts.md) |
| rango y alineación de lecturas, escrituras y accesos a API | [acceso en el código fuente](docs/configured_source_access.md), [capacidad de API](docs/configured_access_capacity.md), [alineación de API](docs/configured_access_alignment.md), [punteros devueltos](docs/configured_return_pointer.md), [reasignación de punteros](docs/configured_pointer_bindings.md) |
| bucles y contadores en comprobaciones ordenadas | [for](docs/configured_for_loops.md), [do-while](docs/configured_do_while.md), [actualizaciones sin signo](docs/configured_unsigned_updates.md), [parámetros enteros](docs/configured_integer_parameters.md) |
| contratos de asignación, límites de pool y heap, regiones de memoria | [asignación](docs/configured_allocation.md), [regiones de memoria](docs/configured_memory_regions.md) |
| profundidad de llamadas y uso de pila (a partir de la salida `-fstack-usage` del compilador) | [profundidad de llamadas](docs/configured_call_depth.md), [uso de pila](docs/configured_stack_usage.md) |
| mapas de registros MMIO (solo lectura / solo escritura, write-1-to-clear, read-to-clear, bits reservados, ancho de acceso, barreras requeridas) | [MMIO](docs/configured_mmio.md) |
| cotas de tiempo de ejecución suministradas por una herramienta WCET externa, ligadas a la build | [tiempo de ejecución](docs/configured_execution_time.md) |
| vinculación de los archivos de contratos con las fuentes, opciones de compilación y destino para los que se escribieron | [artefactos](docs/configured_contract_artifacts.md), [compilación](docs/configured_contract_compilation.md), [destino](docs/configured_contract_target.md) |

Cada obligación se reporta como `verified`, `conditional` (se cumple bajo contratos externos, que
el resultado enumera como supuestos), `unverified` o `violation`. Todo lo que koichiro no puede
resolver es `unverified`, y la ejecución solo pasa cuando cada obligación es `verified`, o
`conditional` sobre supuestos que el archivo de proyecto acepta explícitamente. Los documentos
anteriores están en japonés, y cada uno indica lo que no cubre.
[`demo/safety/`](demo/safety/) y [`demo/dma/`](demo/dma/) son ejemplos prácticos sobre
dispositivos ficticios.
[`demo/littlefs/`](demo/littlefs/README.md) mide la comprobación de efectos sobre littlefs frente al grafo
de llamadas del compilador: 2.774 veredictos, ninguno erróneo.
[`demo/freertos/`](demo/freertos/README.md) mide del mismo modo la comprobación del contexto de ejecución
sobre el núcleo de FreeRTOS — qué funciones exportadas pueden ejecutarse en una interrupción: 5.412
veredictos, ninguno erróneo.
[`contracts/c-library.contracts.json`](contracts/c-library.contracts.json) es un paquete de contratos para
las funciones de cadenas de C y los builtins del compilador, que un proyecto puede adoptar.

## Qué promete y qué no promete un GREEN

Un GREEN significa: dentro de las comprobaciones que se ejecutaron, sobre el código que koichiro
analizó, cada vía se ajusta a los contratos declarados. No significa:

- **Seguro más allá de los ejes activados.** En un archivo sin `@spatial` no se ha comprobado
  ningún límite; donde `@koichiro` marca parte de un archivo, en el resto no se ha comprobado nada.
- **Seguro más allá de los contratos.** Un contrato sobre código que koichiro no vio se toma por
  confianza, y se enumera como frontera de confianza; `@unsafe` es la palabra del autor, y también
  se enumera. `verified` es la respuesta en la que nada se toma por confianza.
- **Seguro más allá de lo que define la build.** El código excluido por el preprocesador, un
  `compile_commands.json` distinto o un destino distinto no se analizaron.

Lo que koichiro no puede modelar lo rechaza en lugar de omitirlo: `UNSTRUCTURED_GOTO` (gotos hacia
atrás, saltos a etiquetas anidadas, gotos computados), `LOOP_FIXPOINT_LIMIT`,
`UNSUPPORTED_CONSTRUCT` y `unverified` bajo `--safety`. En código real de gran tamaño estos
rechazos forman parte del resultado — una función que contiene uno sigue en RED hasta que se
reestructura o se declara.

Si encuentras un GREEN que no debería serlo, repórtalo con una reproducción mínima: es el tipo de
fallo más grave que puede tener koichiro.

## Arquitectura

El motor de análisis está desacoplado del front-end: trabaja sobre una IR independiente del
front-end, de modo que analizar C/C++ es una pieza reemplazable.

```
*.c / *.cpp  ──▶ libclang front-end  ┐
                 (src/frontend_c.nim) ├─▶ Program IR ─▶ typestate engine ─▶ diagnostics
*.mc         ──▶ mini-format parser  ┘   (src/ir.nim)   (src/analyze.nim)
                 (src/parse.nim)
```

| archivo | función |
|---|---|
| `src/ir.nim` | IR independiente del front-end (`Program`: recursos + árbol de sentencias) |
| `src/analyze.nim` | motor de typestate (orígenes, fusión may-set, punto fijo de bucles, detección de fugas, cobertura) |
| `src/clang.nim` | FFI mínimo de libclang (estructuras por valor conformes al ABI de C) |
| `src/frontend_c.nim`, `src/cfront_*.nim` | bajan C/C++ real y los comentarios de anotación a `Program` |
| `src/annotations/` | registro del vocabulario de anotaciones |
| `src/compile_db.nim` | extrae los flags de análisis de `compile_commands.json` |
| `src/safety_config.nim`, `src/safety_check.nim` | `--safety`: archivos de proyecto y de contratos, comprobaciones configuradas |
| `src/effect_facts.nim`, `src/protocol_*.nim` | `--safety`: efectos del cierre de llamadas, máquinas de estados y préstamos |
| `src/parse.nim` | parser de mini-formato (fixtures del motor) |
| `src/koichiro.nim` | CLI: reparte por extensión, imprime los diagnósticos |

## Otros lenguajes: el formato de intercambio de IR (experimental)

El motor no lee código fuente: un front end baja cada función a la representación intermedia
(IR) de koichiro, y el motor analiza eso. El front end de C/C++ está integrado. Un front end para
otro lenguaje puede vivir fuera de koichiro y entregar sus funciones como un archivo JSON, que
koichiro analiza como un archivo C:

```sh
koichiro build/parser.koir.json
```

El formato es experimental (`schemaVersion` 0) y lleva lo que lee cada comprobación del motor:
la propiedad y el flujo de control, y los datos de las comprobaciones de límites, bloqueos,
inicialización, uniones etiquetadas y referencias, que la descripción nombra cuando los contiene. También lleva las llamadas que
hace cada función, de modo que una unidad descrita puede figurar entre los `sources` de un
proyecto `--safety` y comprobarse junto con el código C al que llama. koichiro rechaza una descripción
que no entiende por completo, y el front end escribe lo que no pudo traducir como una operación
`unsupported`, que se reporta. Véase [docs/ir_interchange.md](docs/ir_interchange.md) (en
inglés).

## Pruebas

`tests/*.mc` accionan el motor directamente (17 casos), y `tests/ir/*.koir.json` lo hacen a
través del formato de intercambio de IR (103 casos). `tests/c/*.c` y `tests/cpp/*.cpp` llevan
esos escenarios más las comprobaciones específicas de anotaciones en C y C++ reales (438 casos); el
runner baja cada uno vía libclang y verifica los diagnósticos producidos — **incluida su línea de
origen** — frente a los marcadores `//EXPECT CODE` de cada archivo (en la propia línea, o
`//EXPECT CODE@LINE`). Una línea incorrecta o un diagnóstico faltante / sobrante hace fallar la
suite. `tests/run_tests_project.nim` comprueba el resultado de cobertura a nivel de proyecto, las
suites `tests/run_tests_*.py` comprueban `--safety` de extremo a extremo, y
`demo/verify_three_state.py` comprueba el [corpus de tres estados](demo/README_three_state.md) y el
material del servidor MCP generado a partir de él.

## Licencia

koichiro se distribuye bajo la licencia Apache 2.0 ([LICENSE.md](LICENSE.md)). El material procedente de
otros proyectos y sus licencias se registran en [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
