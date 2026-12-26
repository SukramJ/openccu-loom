# OpenCCU-Loom logo files

The mark shows a loom: four horizontal strands held together by one vertical
band. The wordmark puts "OpenCCU-Loom" beside it. All files are SVG drawings;
the PNG files under `png/` are rendered from them.

## Files

| File | Content |
| --- | --- |
| `mark-loom.svg` | mark in colour, for light backgrounds |
| `mark-loom-mono.svg` | mark in one dark colour |
| `mark-loom-inverse.svg` | mark for dark backgrounds |
| `wordmark.svg` | mark and lettering in colour, for light backgrounds |
| `wordmark-mono.svg` | the same in one dark colour |
| `wordmark-inverse.svg` | the same for dark backgrounds |
| `favicon.svg` | mark on a light rounded square, for small sizes |
| `overview.svg` | overview drawing |
| `manifest.webmanifest` | web app manifest: name, colours, icons |

The lettering is live `<text>` with the font stack
`Inter, system-ui, sans-serif`. It therefore depends on the fonts of the
machine that shows it, also when the PNG files are rendered.

## Colours

| Role | Light background | Dark background |
| --- | --- | --- |
| Strands, "OpenCCU" | `#475569` | `#FFFFFF` |
| Band, "-Loom" | `#0F766E` | `#2DD4BF` |
| Single-colour variants | `#0F172A` | |

## Changing a file

This directory is the source. Two places hold copies that are committed too:

| Copy | Used by |
| --- | --- |
| `assets/ui/public/` | the web interface, served under `/app/` |
| `internal/north/ui/assets/logo/` | the pages rendered by the server, served under `/ui/assets/logo/` |

```sh
brew install librsvg   # once, for the PNG files
make assets-sync       # renders the PNG files and updates both copies
```

## Licence

Apache-2.0, like the source code of OpenCCU-Loom.
