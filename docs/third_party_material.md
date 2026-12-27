# Third-party material in this repository

This page explains why [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) lists other projects,
and what those entries do and do not mean. It describes how this project handles such material; it
is not legal advice.

## In short

- koichiro is licensed under the Apache License 2.0 ([LICENSE.md](../LICENSE.md)).
- koichiro links and loads none of the projects in the notices. One is a source of data: the tables of x86-64
  instructions are generated from files of Intel XED, which are kept in `third_party/xed/` at a fixed commit
  with their checksums. Nothing is fetched when koichiro is built. Removing any of the others would not
  change koichiro's behaviour.
- The only other third-party files in the repository are nine test cases from the Juliet Test Suite and
  versions of them edited for the demonstration (annotations and comments added, the optional
  `main` removed). Juliet is in the public domain in the United States and
  under CC0 1.0 elsewhere, so it imposes no conditions.
- Every other entry is there because the documentation, examples or tests quote a line, an
  expression or some identifiers from another project. Those entries are kept as a precaution:
  attribution is given even where the quotation is too short for any license to require it.

## What the material is, and why it is here

| Kind | Where | Why |
|---|---|---|
| Test cases from the Juliet Test Suite | `demo/juliet`, `demo/juliet_annotated`, `demo/juliet_rewritten` | The three-state demonstration (unannotated, annotated, rewritten) is built on recognised CWE test cases. Most of the corpus is written for koichiro in the same style; nine files are taken from the suite as they are. |
| Lines of real code shown to explain findings | `demo/imagemagick/README.md` | When koichiro is measured on a real project, the write-up shows the lines a finding is about, so that a reader can check it. |
| Minimal reproductions of published vulnerabilities | the `*_cve_*` files in `demo/juliet*` | A few lines that reproduce the mechanism of OpenSSL CVE-2014-0160 and curl CVE-2016-8619 / CVE-2018-16840, so that the corpus shows koichiro on the shape of a real bug. They are written for koichiro, but keep the original function and variable names, and the Heartbleed one keeps the original copy line, so that the reproduction can be recognised. |
| Annotation headers for projects koichiro is applied to | `demo/imagemagick/*.h`, `demo/zlib/` | They let koichiro analyse ImageMagick and zlib without editing them, by naming their functions and fields. They contain no code of those projects; their comments quote a few short expressions. |
| Comments naming code shapes | `internal/`, `tests/`, `demo/juliet*`, `integrations/agent/koichiro/references/annotations.md`, the READMEs | Comments that explain a rule by the real-world code it was made for (for example jsmn's `toksuper < toknext <= num_tokens`, an ImageMagick destructor, Ring-Buffer's `buffer_mask`, or the QuickJS function a test reproduces the shape of). The test inputs around them are written for koichiro. Comments are not compiled into koichiro. |

## What the attributions do and do not mean

- **Not dependencies.** Building and running koichiro needs only Go, a C compiler and libclang (loaded from
  the system at run time). None of the quoted projects is among them.
- **The executable `koichiro` carries the examples.** Its MCP server shows an agent the files of
  `demo/juliet*` and the annotation reference, so they are in it as text, with what they quote. They
  are not run. Whoever distributes the executable includes `THIRD_PARTY_NOTICES.md` and the texts of `licenses/`, as the release
  archives do. The other quotations are in documentation, comments, demonstration files and test
  inputs only. Besides, the executables contain koichiro's own code and the Go runtime and standard library
  (BSD 3-Clause), whose notice is in `licenses/` too.
- **No endorsement.** Naming a project, its authors or its marks only identifies the code being
  described. koichiro is not affiliated with or endorsed by any of them.
- **Precautionary.** For each quoted project the notices give the copyright holders and an unmodified
  copy of its license under [licenses/](../licenses/), taken from the commit recorded there. This is
  the attribution each license asks for when its software is redistributed, given here even though
  only short quotations are involved.

## OpenSSL

The OpenSSL 1.0.1 license (OpenSSL License with the original SSLeay License) asks for an
acknowledgment of the OpenSSL Project, and forbids using the names "OpenSSL Toolkit" and "OpenSSL
Project" to endorse or promote products, or calling derived products "OpenSSL". The notices therefore
acknowledge the OpenSSL Project for the reproduced line and identifiers only, and state that koichiro
contains no other OpenSSL software. The SSLeay acknowledgments (cryptographic software by Eric Young,
software by Tim Hudson) concern code koichiro does not contain. Current OpenSSL releases (3.0 and later)
are under the Apache License 2.0; the 1.0.1 license is used because the reproduced code is from that
release.

## Redistributing this repository

If you redistribute the repository, or the demonstrations and tests on their own, keep
[THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) and [licenses/](../licenses/) with them. Nothing
further is needed for the Juliet files.

## Adding material

Before material from another project is added, its license and redistribution terms are checked. It
is then recorded in THIRD_PARTY_NOTICES.md in the same commit: source and version, license, the files
that contain it, and the attribution the license asks for — given even when the license would not
require it for the amount quoted — with an unmodified copy of the license under `licenses/`.
