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
| Mac with an Apple chip (M1 or later) | **Not verified**: tried only on the machines of GitHub, waits for reports from real Macs |
| Mac with an Intel chip | **Not supported** |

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
- **Mac with an Apple chip (M1 or later, macOS 13.3 or later).** See [On a Mac](#on-a-mac).

To look around without downloading any model: `omnitalon --demo`.

Uninstalling asks whether to keep the downloaded models. Files that Omnitalon did not create are never deleted.

### On a Mac

The program is free of charge and has no paid Apple signature. macOS blocks such a program when a browser downloaded it, and lets it run when the Terminal did: the first way is the shortest.

**With the Terminal.** Open *Terminal* (press Command and Space, type `Terminal`, press Return), paste this line and press Return:

```sh
(cd "$(mktemp -d)" && curl -fL https://github.com/Omniatek-fr/omnitalon/releases/download/v0.1.0-beta.4/omnitalon-0.1.0-beta.4-macos-arm64.tar.gz | tar xzf - && ./omnitalon-*/install.sh && open ~/Applications/Omnitalon.app)
```

It downloads the archive, checks its files, copies Omnitalon into the *Applications* folder of your account and opens it in your browser. No password is asked. Next time, open Omnitalon with Spotlight (Command and Space, then `Omnitalon`). The same line, taken from the page of a later version, updates it.

**With the Finder**, on macOS 15 and later:

1. Download `omnitalon-<version>-macos-arm64.tar.gz` from the [releases page](https://github.com/Omniatek-fr/omnitalon/releases) and double-click it in *Downloads*. A folder appears.
2. Drag *Omnitalon* from this folder to *Applications*, before you open it.
3. Open it. macOS says that it cannot check it: choose *Done*, not *Move to Trash*.
4. Open *System Settings*, *Privacy & Security*, and scroll down to *Security*. Next to the line about Omnitalon, choose *Open Anyway*. This button stays about one hour after step 3.
5. Confirm with *Open Anyway* and your password. macOS does not ask again.

Omnitalon has no window and no icon in the Dock: it is a page of your browser. *Settings*, *Stop Omnitalon* stops it; it also stops by itself after ten minutes without use.

**Send the diagnostic file.** If something fails, or to say that everything works: in Omnitalon, open *Settings*, then *Diagnostic file*. You see the text, and you save it as a file to send. If the page does not open, paste this in the Terminal: it writes the file in *Downloads*.

```sh
~/.local/bin/omnitalon report
```

After an installation with the Finder, the command is `/Applications/Omnitalon.app/Contents/MacOS/omnitalon report`.

**Uninstall.** Paste this in the Terminal. It asks whether to keep the models:

```sh
sh ~/Applications/Omnitalon.app/Contents/Resources/uninstall.sh
```

After an installation with the Finder, remove the `~` at the beginning of the path. The application in the Trash alone would leave its data and its models on the disk.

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
- One engine for now, llama.cpp. It has no version for Macs with an Intel chip.

## Give feedback

*Share my results* and *Report a problem* show you a text, without your name, the name of your PC or your folders. You can edit it. It leaves your PC only if you copy it or open the GitHub form, which receives it already filled in; it becomes public when you submit the form. `omnitalon diag` prints what the program reads of your cards: it helps when a card is not recognized.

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
