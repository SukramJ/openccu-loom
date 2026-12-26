# Provenance

Where the files of this repository come from, and which check holds what they
say. The check is the Go test
[`script/headercheck`](../../script/headercheck/headercheck_test.go).

## Rules

1. Every source file opens with two lines, after an interpreter line, a build
   constraint, a Docker directive or the name line of a ReGa script:

   ```text
   // SPDX-License-Identifier: Apache-2.0
   // Copyright (C) 2026 The openccu-loom Authors.
   ```

   The authors are those of [`AUTHORS`](../../AUTHORS).
2. OpenCCU-Loom as a whole is a semantic port of aiohomematic. That is stated in
   [`NOTICE`](../../NOTICE),
   [`THIRD-PARTY-NOTICES.md`](../../THIRD-PARTY-NOTICES.md) and
   [`docs/attribution.md`](../../docs/attribution.md), not in the single files.
3. A file with a portion of another project names it on the second line, with
   holder and licence as the source gives them; a source that names no holder
   gets none:

   ```text
   // Copyright (C) 2026 The openccu-loom Authors. Portions derived from <work>, Copyright <years> <holder>, <licence>.
   ```

   A further project follows as a sentence of the same form on the same line. A
   portion is about five statements, members or table rows in the source's order
   that neither a protocol nor a required behaviour fixes; in doubt it is one. A
   test that names a project as where a value, a case or a behaviour is from has
   its notice too.
4. Before a work is added, its licence is read in its own `LICENSE` file. If
   that names no licence, the portion is not taken over.
5. A file that follows a source file function by function says so in a comment
   of its own: `// Structure: parallel to <path> (<work>) — <reason>.`
6. The Matter specification is cited by section, name and value, never by its
   sentences.
7. A comment says what holds and why, without the number of a working paper.

A generated file gets its head from its generator.

## Checks

| Rule | Check |
| --- | --- |
| 1, 3, 5 | `TestAuthors`, `TestHeads`: every tracked file has its head or a row of `unheaded.tsv`; a comment that states a port, a portion or a structure, and a test that names a work, have the notice or a row of `decided.tsv` |
| 3 | `TestNotices`: [`THIRD-PARTY-NOTICES.md`](../../THIRD-PARTY-NOTICES.md) lists exactly the works the files name, each with the notice and the licence texts of `works.tsv` and with its files |
| 6 | `make spectext-check`: eight words of the specification in a row, in any tracked text without a row of `verbatim.tsv`. Runs locally; `MATTER_SPEC_TEXT` names the directory with the four documents as text files |
| 7 | `TestNoLabels`, except for the files of `labelled.tsv` |

All but `make spectext-check` run with `go test ./...`. `TestGuardRefuses` and
`TestSpecificationTextFinds` plant a case for each. The lists stand beside the
test:

| File | Holds |
| --- | --- |
| `works.tsv` | the works: name, notice, licence, texts, and the expression a comment names it by |
| `unheaded.tsv` | the files without a head, the work they are of, and the reason |
| `decided.tsv` | the files that name a work and have no portion of it, with what was read |
| `labelled.tsv` | the files that may have the number of a working paper, with the reason |
| `verbatim.tsv` | the files the comparison with the specification leaves out |

## Limits

The checks hold what a file says, not whether it says enough: text, lists or a
structure taken over without a word of it are found by comparing with the
source, which is a read and no part of the tests.
