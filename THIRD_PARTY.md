# Third-party components

The full texts are in `licenses/`, taken from the versions listed here.

## In the program

| Component | Version | Use | License | Text |
|---|---|---|---|---|
| [Ignis](https://github.com/nixiz0/Ignis) | unversioned copy | scoring rules: `scoring.py`, `stats.py` and a part of `sandbox.py` in `internal/scoring/py`, and the comparison rules rewritten in Go in `internal/chat/when.go` | MIT | below |
| [Go](https://go.dev/) standard library and runtime, with the `golang.org/x` packages that they include | 1.27.5 | everywhere | BSD-3-Clause | `go/` |
| [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) | v0.51.0 | system calls | BSD-3-Clause | `go/` (same text) |
| [wazero](https://github.com/tetratelabs/wazero) | v1.12.0 | WebAssembly runtime | Apache-2.0 | `wazero/` |
| [go-sqlite3](https://github.com/ncruces/go-sqlite3) | v0.39.1 | SQLite for Go | MIT | `go-sqlite3/` |
| [go-sqlite3-wasm](https://github.com/ncruces/go-sqlite3-wasm) | v6.9.35500 | SQLite translated to Go | MIT-0 | `go-sqlite3-wasm/` |
| [SQLite](https://sqlite.org/) and its extensions decimal, ieee754, regexp, series and uint | 3.55.0 | database, inside go-sqlite3-wasm | public domain | `sqlite/` |
| [wasm2go](https://github.com/ncruces/wasm2go): the C library of its `libc-gen`, with the TLSF memory allocator | v0.5.0 | under SQLite, inside go-sqlite3-wasm | MIT | `wasm2go/` |
| [julianday](https://github.com/ncruces/julianday) | v1.0.0 | dates of go-sqlite3 | MIT | `julianday/` |
| [toml](https://github.com/BurntSushi/toml) | v1.6.0 | reads the questions of the bank | MIT | `toml/` |
| [CPython](https://www.python.org/), built for WASI by [brettcannon/cpython-wasi-build](https://github.com/brettcannon/cpython-wasi-build) | 3.14.11 | embedded interpreter (debug sections removed) and part of the standard library (compiled) | PSF-2.0 | `cpython/` |

## In the interface

The page that the program serves holds these parts, and shows their texts at `/third-party.html`. The build of `web/` takes the texts from the packages; the archives of a release hold them in `licenses/web/`.

| Component | Version | Use | License |
|---|---|---|---|
| [Archivo](https://github.com/Omnibus-Type/Archivo), packaged by [Fontsource](https://fontsource.org/) | 6.0.1 | typeface | OFL-1.1 |
| [Apache ECharts](https://echarts.apache.org/) | 6.1.0 | charts | Apache-2.0 |
| [zrender](https://github.com/ecomfe/zrender) | 6.1.0 | drawing, under ECharts | BSD-3-Clause |
| [tslib](https://github.com/microsoft/tslib) | 2.3.0 | under ECharts | 0BSD |
| [React](https://react.dev/) and React DOM | 19.3.1 | interface | MIT |
| [scheduler](https://github.com/facebook/react) | 0.28.0 | under React DOM | MIT |

## Linked into the embedded CPython (`python.wasm`)

| Component | Version | License | Text |
|---|---|---|---|
| Software that CPython includes: libmpdec, dtoa, Mersenne Twister, SipHash24 and others | with CPython 3.14.11 | BSD, MIT and similar | `cpython/incorporated-software.rst` |
| [Expat](https://libexpat.github.io/) | with CPython 3.14.11 | MIT | `cpython/expat-COPYING` |
| [HACL*](https://github.com/hacl-star/hacl-star) and the KaRaMeL headers | with CPython 3.14.11 | MIT | `hacl-star/` |
| [wasi-libc](https://github.com/WebAssembly/wasi-libc) | b9ef79d7 (wasi-sdk 24) | MIT, chosen among its three licenses | `wasi-libc/` |
| musl, in wasi-libc | same | MIT | `wasi-libc/musl-COPYRIGHT` |
| cloudlibc, in wasi-libc | same | BSD-2-Clause | `wasi-libc/cloudlibc-LICENSE` |
| dlmalloc, in wasi-libc | 2.8.6 | CC0 (public domain) | `wasi-libc/dlmalloc-NOTICE` |
| [LLVM compiler-rt](https://compiler-rt.llvm.org/) | 18.1.2 (wasi-sdk 24) | Apache-2.0 with LLVM exceptions | `compiler-rt/` |

## Downloaded at run time, not redistributed

| Component | Version | Use | License |
|---|---|---|---|
| [llama.cpp](https://github.com/ggml-org/llama.cpp) | b13368 | inference engine, in the builds processor, Vulkan, CUDA 12 (Windows and Linux), CUDA 13 (Windows) and Metal (macOS) | [MIT](https://github.com/ggml-org/llama.cpp/blob/b13368/LICENSE) |
| NVIDIA CUDA runtime libraries (`cudart`, `cublas`, `cublasLt`), from the `cudart-llama` archives of the llama.cpp release b13368 | 12.4 and 13.5 on Windows, 12.8 on Linux | CUDA builds only: the PC downloads them and places them next to the engine | NVIDIA CUDA Toolkit license, not included in this program or its archives |
| Microsoft Visual C++ runtime: `msvcp140.dll`, `vcruntime140.dll`, `vcruntime140_1.dll`, from the [msvc-runtime](https://pypi.org/project/msvc-runtime/) wheel 14.51.36231 | 14.51.36231 | Windows only, and only when the PC lacks version 14.40 or later of them: the PC downloads them and places them next to `llama-server.exe` | Microsoft property, not included in this program or its archives; the PC checks their digests and their Microsoft signature |

## Ignis

```
MIT License

Copyright (c) 2026 The Ignis contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
