# Omnitalon

**Find the best local language model for your PC and your need, from measures made on your PC.**

[Français](README.fr.md)

![The answer of Omnitalon](docs/images/answer-en.png)

Tools that recommend a model work from specifications and published scores. Omnitalon downloads a few candidates, asks them the same questions on *your* PC, times them, tries their settings, and gives one answer: this model, with these settings, this fast, this often right, with its margin of error. Then it launches it.

You need no knowledge of engines, quantization or command lines. Every figure and every setting is one click away for those who want them.

> The pictures come from `omnitalon --demo`: the PC, the models and the figures in them are invented.

## State of the beta

What has been tried for real with the versions up to 0.1.0-beta.3, and what has not:

| | State |
|---|---|
| Windows 11 26H2, without a graphics card (virtual machine) | **Verified**: installer, interface in Edge, a trial killed in the middle and resumed, an Express trial to its answer, launch of the model and its chat page |
| Linux with an NVIDIA RTX 2070 SUPER (PC, in a container) | **Verified**: two whole Full trials of three models each, chat and code, with CUDA, on the card and spilling into system memory |
| Linux, without a graphics card (container) | **Verified**: download, trial killed in the middle and resumed, answer, launch, chat, stop, uninstall; interface in Chromium |
| Windows with a graphics card | **Not verified** |
| AMD and Intel cards, integrated graphics | **Not verified**: the reading of their memory comes from the documentation of the systems |
| Windows 10 | **Not verified** |
| Firefox | **Not verified** |
| Exports to Ollama and LM Studio | **Not verified**: the texts come from their documentation |
| macOS | **Not supported** |

If one of the lines that are not verified is your PC, your report is worth a lot: see [Give feedback](#give-feedback).

## What it does

1. **Your PC.** Reads the graphics card, the memory, the disk and the programs that use the card.
2. **Your need.** Four questions: the use (chat, documents, code, tools, reasoning), the length of your texts, what matters most, and whether the PC is shared meanwhile.
3. **The plan.** Models that fit, with the reason of each choice, its size and the time it will take. Remove one, or add a GGUF file you already have.
4. **The trials.** They can be stopped and resumed. When the program is killed in the middle, the measures already made stay.
5. **Your answer.** Launch the model and chat, create a shortcut, copy the command, use its OpenAI-compatible address, or export it to Ollama or LM Studio.

| Formula | Content | Expected time with a graphics card, downloads excluded |
|---|---|---|
| Express | one model, or the next ones if it does not suit: speed, settings, and 12 questions that give a rough idea of the quality | about 25 min |
| Full | up to three models, their speed and quality, the settings of the best one. A model too long for this hour gives way to a quicker one | about 1 h, more on a slow PC |
| Night | up to six models, more precise measures | several hours |

These times are estimates. The plan computes them again for your PC, and the trial corrects them with its measures.

![The plan](docs/images/plan-en.png)
![A trial in progress](docs/images/trials-en.png)

## Install

Downloads are on the [releases page](https://github.com/Omniatek-fr/omnitalon/releases), with their checksums.

- **Windows 11 (x64).** Run the installer. It needs no administrator rights. The program is not signed: Windows shows a warning. Compare the checksum of the file with `SHA256SUMS`, then choose *More info*, *Run anyway*. The zip archive needs no installation: open `omnitalonw.exe`.
  - **If Smart App Control is on** (Windows Security, App & browser control), Windows blocks unsigned programs without a way around it. It decides file by file. On our test machine it blocked the installer, `omnitalonw.exe` and the `omnitalon.exe` of this release, although it had accepted earlier builds of the same program. You can try `omnitalon.exe` from the zip archive; if it stays blocked, this beta cannot run on that PC. Do not turn the protection off for Omnitalon: some versions of Windows cannot turn it on again.
- **Linux (x64, glibc 2.34 or later).** Unpack the archive and run `./install.sh`, as your own user.

To look around without downloading any model: `omnitalon --demo`.

Uninstalling asks whether to keep the downloaded models. Files that Omnitalon did not create are never deleted.

## What it contacts

Omnitalon has no account, no telemetry and no server. It listens on 127.0.0.1 only. It downloads from these addresses, and sends them nothing about you:

| Address | For |
|---|---|
| `github.com`, `release-assets.githubusercontent.com` | llama.cpp |
| `huggingface.co`, `*.hf.co` | the models |
| `files.pythonhosted.org` | on Windows, the Microsoft Visual C++ libraries when they are missing |

Every download is checked against a digest written in the program. Once the engine and the models are there, a trial or a chat downloads nothing.

Code written by the models under test runs in WebAssembly, in a separate process, without access to your files or to the network.

## Limits

- The questions measure conversation, instructions, summaries, languages, extraction, long documents, code, tools, reasoning and general knowledge, in French or in English. They do not measure creative writing, role play or images.
- With 60 questions, the margin is about 9 points around 85 %. Two models within the margin are shown as tied.
- Close games and videos during a trial: another program that uses the card changes the measures.
- One engine for now, llama.cpp. macOS is not supported.

## Give feedback

When something fails, *Diagnostic file*, on the screen of the failure and in the settings, shows you a text file that describes your PC, the last trials and what failed, without your name, the name of your PC or your folders, and without your chats. Save it, read it, then send it to the person who told you about Omnitalon, or attach it to an issue on GitHub. If the interface does not open, `omnitalon report` writes the same file in your Downloads folder.

*Share my results* and *Report on GitHub* show you a text, without your name, the name of your PC or your folders. You can edit it. It leaves your PC only if you copy it or open the GitHub form, which receives it already filled in; it becomes public when you submit the form. `omnitalon diag` prints what the program reads of your cards: it helps when a card is not recognized.

## Build from source

Go 1.27.5, Node 22.18 or later, and [uv](https://docs.astral.sh/uv/) (it runs the script that compiles a part of the Python library).

```sh
go run ./tools/assets                          # CPython for WebAssembly, checked by digest
(cd web && npm ci && npm run build)            # the interface, copied into internal/server/dist
CGO_ENABLED=0 go build ./cmd/omnitalon
```

`tools/build.sh <version>` builds the archives of a release, and the Windows installer when Inno Setup is there. See [CONTRIBUTING.md](CONTRIBUTING.md) and [docs/architecture.md](docs/architecture.md).

## Credits

- [llama.cpp](https://github.com/ggml-org/llama.cpp) runs the models.
- Ignis, whose scoring and statistics rules are used here.
- [wazero](https://github.com/tetratelabs/wazero), [CPython](https://www.python.org/), [SQLite](https://sqlite.org/) with [go-sqlite3](https://github.com/ncruces/go-sqlite3), [React](https://react.dev/), [Apache ECharts](https://echarts.apache.org/) and [Archivo](https://github.com/Omnibus-Type/Archivo).
- The people who publish open models.

All components and their licenses: [THIRD_PARTY.md](THIRD_PARTY.md). Omnitalon is under the [MIT license](LICENSE); each model has its own, which the plan shows when it has conditions.
