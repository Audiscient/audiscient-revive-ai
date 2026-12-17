# Third-party notices

The project license applies to Brandon Belong's original work. These components retain their own terms.

- **Go TOML v2.4.3** by Thomas Pelletier uses the [MIT license](LICENSES/go-toml.txt). The source distribution includes the vendored package and its module checksums.
- **Go runtime and standard library** are distributed under the [Go license](LICENSES/Go-BSD.txt). The bundled Zstandard decoder from Go includes its [BSD license](LICENSES/Zstd-BSD.txt) and [patent notice](LICENSES/Zstd-PATENTS.txt).
- **OpenAI Codex configuration schema** is copyright 2025 OpenAI. See the [Apache 2.0 license](LICENSES/Apache-2.0.txt) and [upstream notice](LICENSES/Codex-NOTICE.txt). This project uses a modified offline projection of the [pinned schema](https://github.com/openai/codex/blob/91a93b32ab8c5912135977df3d06accf9bd0258f/codex-rs/core/config.schema.json). The notice is reproduced for attribution. The app does not bundle the Ratatui interface.

## Configuration rule provenance

Revision `91a93b32ab8c5912135977df3d06accf9bd0258f` in `openai/codex` is a verified reproducible source for the shipped rules. Its Git blob is `432513da474c1ce3ca359792f710f690350cba24`. This identifies matching source content. The original generation date is unknown.

The projection omits schema declarations, titles, defaults and descriptions. It represents the unrestricted boolean schema as an empty object, writes integer-valued limits as integers, sorts keys and minifies the JSON. It resolves no external references. The resulting SHA-256 is `cd17254b044218065deb06a3482570d0eb5a75de6847e4e967c73870e8b41eaf`.

With the source distribution and a local copy of the upstream file, run `python tools/verify_schema.py path/to/config.schema.json` to check the upstream digest and reproduce the bundled bytes. Without a path the script verifies the bundled digest only.

Third-party names identify compatibility. OpenAI has not endorsed this independent project.
