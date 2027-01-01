# Architecture

Omnitalon is one Go program. It serves its interface on 127.0.0.1, runs one engine (llama.cpp) and one trial at a time, and keeps everything in one SQLite file.

| Package | Role | May import |
|---|---|---|
| `fault` | an error as a code and values, translated by the interface | - |
| `hardware` | cards, memory, disk, programs using a card | `fault` |
| `engine`, `engine/llamacpp`, `engine/fetch` | pinned llama.cpp variants: download, prove, start, stop | `fault`, `guard`, `hardware` |
| `models` | embedded list, downloads, GGUF headers, memory fit | `fault`, `hardware`, `engine/fetch` |
| `bank` | questions in French and English | `scoring` |
| `sandbox`, `scoring` | run and score answers in a closed process | `guard` |
| `chat` | client of the chat API of a running model: text, tools, speeds | - |
| `measure` | plays one step on a loaded model. The engine and the bank come through its interfaces | `chat`, `choice`, `fault`, `hardware`, `sandbox`, `scoring` |
| `choice` | rules: time, triage, finalists, choice, tuning. Pure | - |
| `store` | SQLite | types of the packages above, and of `api` |
| `trial` | the next task from what the store holds, and the loop that runs it | all of the above |
| `launch` | the chosen model for real use: start, command, shortcut, exports, clean-up, uninstall | `com`, `engine/llamacpp`, `measure`, `api`, `fault`, `hardware` |
| `share` | texts to share, and the one masking of private data | `api`, `fault`, `hardware` |
| `report` | the diagnostic file, and the log of the program | `store`, `share`, `engine/llamacpp`, `hardware` |
| `words` | the sentences of the interface, for the commands of the terminal. It embeds `web/src/i18n/*.json` | `fault` |
| `guard` | macOS: a second process of the program that ends the engine and the sandbox when the program is killed | - |
| `com` | calls of the COM interfaces of Windows | - |
| `pick` | the window of the system to choose a folder or a model | `com` |
| `instance` | folders, single instance, browser, sleep | `fault` |
| `api` | JSON types of the interface | types only |
| `server` | HTTP server, guard, events, embedded interface | `api`, `fault` |
| `app` | joins everything: it is the `server.Core` of the program and of its demo. The plan, the settings, the adapters between the packages | all of the above |
| `cmd/omnitalon` | the commands | `app`, `server`, `instance` |

## A trial

`trial.Next(view)` is a pure function: it reads what the store holds and says what to do next. `trial.Runner` does it, writes the result in one transaction, publishes the state, and asks again. Nothing else remembers the progress, so resuming is calling `Next` again.

1. **Engine.** The first variant of `engine.Variants` that passes `engine.Prove`.
2. **Models.** Download, start at the requested context, check memory and card, then an easy question with a known answer. A wrong or empty answer on a card: next variant, down to the processor. A dense model that overflows the card starts again with a q8_0 cache before it is put aside.
3. **Triage.** Warm-up, three writings, a reading of 4 000 tokens and one of the length of the need, 12 questions. Out: does not start, card not used, memory, under 8 tokens/s, fewer than half of the scored questions right. A slow model stays when no quicker one is left. In Full, a model whose 60 questions would take more than the hour (from the mean of each family in its first ones, 4 to 12) is put aside in the same way (`model.long`); when they all would, the best one goes on alone. When that would leave nobody, the best of the models put aside for their speed or their answers stays: the answer then carries `quality.poor`. A trial fails only when no model could run.
   Express begins with one model. The next ones of the plan, two at most, are spares: one is downloaded and tried only when nobody before it is quick enough and has two thirds of the questions right. The best score wins. A spare that cannot be downloaded is put aside.
4. **Quality** (full, night). Two finalists. Hidden codes when the context reaches 32 768. Pass 1 of 60 questions for each, then passes 2 and 3 in turn while the budget lasts; always all three at night. The 12 answers of the triage count as pass 1.
5. **Tuning** of the winner at the requested context: one setting at a time (on the processor of a Mac the engine begins with the performance cores, so only all the cores are tried), then the start again, the combination, the best one alone, the combination without q8_0. A setting counts above 3 % of time gained. Express never tries q8_0.
6. **Control.** A q8_0 cache kept by the tuning has its quality measured again and is refused if it drops.
   At night, the hidden codes are then searched in bigger contexts, up to the one of the model.
7. **Answer.** Written once.

A step that was interrupted is not written: it is played again. A failure of the program or of the PC never counts against a model. A configuration that kills its engine twice before any step is put aside.

## When the program is killed

The engine and the sandbox die with the program. Windows does it with a Job, Linux with `Pdeathsig`. macOS has neither: for each of them the program first starts a guard, which is the program itself with a hidden command. The guard leads a process group and blocks on a pipe that only the program holds; the engine starts inside that group. When the pipe closes, the guard kills the group. A normal stop kills the group too, then releases its number.

macOS does not limit the memory of a process either (`RLIMIT_DATA` counts the whole address space there): the child of the sandbox watches its own footprint and ends above 1 GiB.

## Local server

Listens on 127.0.0.1, ports 21100 to 21109; the launched model uses 21110 to 21119; trials use 21200 to 21999.

- Every request: exact `Host`; `Origin`, when present, must be ours; `Sec-Fetch-Site`, when present, must be `same-origin` or `none`.
- Every write: `Origin` must be present and ours.
- The program opens the browser at `/#t=<token>`. The page posts it to `/api/v1/session`, gets an `HttpOnly; SameSite=Strict` cookie whose name holds the port, and clears the fragment. A token serves once; the next one is written in `instance.json`, where a second start of the program reads it; if it cannot be written, the one before stays valid. Two tabs that load the same address together: one gets 401 before the cookie of the other arrives. After a 401 on `POST session`, the page therefore waits 500 ms and reads `GET run` once; it asks the user to reopen Omnitalon only if that is 401 too. Everything under `/api/v1` except `POST session` asks for the cookie.
- `Content-Security-Policy: default-src 'self'`, no CORS header, `no-store` on the API.
- llama-server always starts with `--cors-origins localhost`: without it any web page could talk to the model.

- `/#t=<token>&p=/answer?id=3` opens a given screen: a shortcut uses it.

## Files of the program

Everything is in one folder (`%LOCALAPPDATA%\Omnitalon`, `~/.local/share/omnitalon`, `~/Library/Application Support/Omnitalon`, or `--data`).

| Name | Content |
|---|---|
| `omnitalon.db` | trials, settings, list of the downloaded files |
| `omnitalon-engine/` | llama.cpp, one folder per build and variant (on a Mac, Metal and the processor share the same files). The folders of other builds go at the start |
| `models/` | `<repository>/<file>`, unless the settings give another folder |
| `cache/<version>/` | compiled sandbox |
| `omnitalon.log`, `omnitalon.old.log` | the program: 2 MB at most, then it becomes the old one |
| `engine.log`, `launch.log` | the last start of the engine of the trial, of the launched model |
| `crash.log` | what Go says when a goroutine panics: moved to the log at the next start |
| `instance.lock` | locked by the program that runs, for every session of the PC. The file stays |
| `instance.json` | how to reach that program. Only its owner, or a program that has the lock, removes it |

A file of a model is deleted only when the program downloaded it: it is then in the table `file`. A file that was there before is used where it is, and never replaced.

## Diagnostic file

A tester sends one text file, that `report.Build` writes for the pages and for `omnitalon report [--out FILE] [--data FOLDER]`: a header in French and in English, the program, what it is doing, the last trials with each step, the readings of the PC (those of `omnitalon diag`), the settings, and the end of the three logs. It stays under a million bytes and takes a minute at most: a part that fails or does not end says so, and the others are there. The command reads a copy of the database, so it works while the interface is open and when it cannot open.

- `share.Masker` masks the whole text, the log when it is written, and the texts for GitHub. It knows the names of the user and of the PC, and the folders of the models; it finds by their form other personal folders, disks, serial numbers, e-mail and home network addresses, keys, and the token of the local address. The folders that every PC has stay.
- The log never holds a question, an answer, a chat, nor the names of the programs of the user. llama-server quotes a request that it cannot read, or an answer: once it serves, only the lines of `launch.log` that hold numbers are kept, here and in the text for GitHub.
- The log says: the start (version, system, options without paths), each reading of the PC, each engine tried and the reason of a refusal with the end of its log, each download, each start of a model, each step of a trial, each fault answered to the pages, and the end. A start that does not follow an end means that the program was killed.

## Choosing a folder or a file

A web page never learns a full path, so the program opens the window of the system: `IFileOpenDialog` on Windows, with the window in front (the browser) as its owner; `osascript` on macOS; `zenity`, else `kdialog`, on Linux. Where no window can open (no graphical session, a service, SSH, neither program), `GET pick` says so, the page shows no button, and the field works alone.

- `POST pick` answers when the user closes the window. Its answer begins at once and a space follows every 15 seconds before the JSON: Safari gives up after one minute without a byte, Firefox after five. What goes wrong once the window is asked for is thus in `Picked.fault`, with the status 200.
- One window at a time (`pick.open`). It closes when the request ends: the page is closed, reloaded or shows another screen, or the program stops.
- Nothing is saved. The path goes in the field, and takes the checks of a typed one: then `PUT settings` or `POST plan/models`. On a Mac the window lets every file be chosen, since macOS may gray out an extension that it does not know: the checks refuse what is not a model.
- `GET folder` gives the free room under the field. Under 20 GiB it is `small`. An external disk that is not plugged in is `disk.gone`, there, in the plan, in a download and when the setting is saved: a letter without a disk on Windows, a folder missing from `/Volumes` on macOS, from `/media` or `/run/media` on Linux. The page asks again every 3 seconds until the disk is there.
- macOS asks the user the first time that a program reads or writes on an external disk, in Documents, in Downloads or on the desktop. Choosing a folder there does not answer for the program in every case: the question may come when the setting is saved, and the page waits. After a refusal nothing asks again; the fault is `path.wrong` (`unwritable` or `unreadable`), and its sentence on a Mac says where to allow Omnitalon. The name in the question is the one of the program that started Omnitalon: Terminal, when it runs there.

## Plan

`app.Plan` takes `models.Pick`, cuts it to the size of the formula, and adds the files of the user. When nothing fits, the problem says what holds the card and what it could hold once free; `processor` and `shorter` are among its values when the processor, or shorter texts, leave a model to try. `Need.processor` leaves the card alone.

What stays for the other programs is `models.KeepMiB`, called through `trial.KeepMiB(need, machine)` by the plan and by the trial. It depends on the size of the memory, never on what is free now. With `Need.processor`, a PC counts as one without a card; a Mac keeps its eighth, as its memory is the same.

| Memory used | Alone | Shared: advised | Shared: least to most |
|---|---|---|---|
| dedicated card | 1 GiB of the card | 2 GiB of the card | 2 GiB to half of the card |
| Mac | 2 GiB of the available memory | an eighth of the memory, 2 GiB at least | 2 GiB to half of the memory |
| PC without a card | 4 GiB of the available memory, or a quarter of a small one | a quarter of the memory | what Alone leaves, to half of the memory |

`Need.keep_mib` is the choice of the user, 0 for the advised amount. A trial keeps the real one in its need and in its configurations; a shared trial older than this field had 2 GiB. The engine gets it as `--fit-target` (`models.FitTarget`), and the launch repeats the line that was measured. `GET need/keep` gives the amounts to choose from, with the biggest model that still fits whole.

The time of the downloads comes from the speed of the last one; when there is none, three seconds are measured on the start of the first model. The testing time is computed from the bandwidth of the memory: it is an estimate until the trial has measures.

Only the hosts of `app.hosts` are contacted, to download, and only from the plan onwards. There is no search for updates yet: `check_updates` is kept for it.

## Macs

The chip of a Mac is a card of kind `unified`: it computes from the memory of the PC, up to the limit that macOS gives it. That limit is its `total_mib`; its `free_mib` is the limit or the available memory, whichever is lower. `Card.Usable` says whether models compute on a card, dedicated or unified.

- Nothing spills on a Mac: what stays out of the card would be in the same memory. A model that fits is `card`, and a start that leaves a part of it out is refused with `model.memory`.
- The available memory is the free, file-backed and purgeable pages of `vm_stat`. A model has two bounds: the limit of the chip less 1 GiB, and the available memory less what the need keeps. A measure stops when less than 1 GiB is available.
- llama.cpp sees the first bound only: Metal reports the limit as free memory, whatever the other programs hold. The `--fit-target` of a Mac is therefore the limit less the lower of the two bounds.
- One archive holds both variants, `metal` and `cpu`. The second one starts with `--device none`.
- The interface takes the sentence `mac.<key>` in place of `<key>` when there is one, and says Mac for PC in the others. `words` does the same in the terminal.

## Commands

`omnitalon` (`--demo`, `--port`, `--no-browser`, `--data`), `launch --trial N`, `stop`, `try`, `diag`, `uninstall --models keep|delete`, `proof`, `bank-check`, `version`. Hidden, started by the program or by its trials: `sandbox-child`, `guard`, `hold-sandbox`, `hold-engine`. For developers, `OMNITALON_ENGINE_ARGS` adds options to every start of llama-server in a trial.

## API

JSON under `/api/v1`. Types: `internal/api/api.go`, mirrored by `web/src/api.ts`. An error is a `fault.Fault` with HTTP 4xx or 5xx: 401 `session.needed`, 404 `trial.missing`, 400 for a wrong request or path, 500 `internal`, 409 for the others. `POST session` and `POST quit` answer 204 without a body.

| Route | Body or answer |
|---|---|
| `POST session` `{token}` | sets the cookie |
| `GET pc`, `POST pc/read` | `PC` (read again) |
| `GET need`, `PUT need` | `Need` |
| `GET need/keep?need=&length=` | `Keep`: the amounts that a shared PC may leave to the other programs, for this use and this length. Both may be missing |
| `GET plan` | `Plan` for the current need |
| `POST plan/models` `{path}` | adds a GGUF of the user: `Plan` |
| `DELETE plan/models?id=`, `POST plan/models/restore?id=` | `Plan` |
| `GET run` | `Run` |
| `POST run/start`, `run/stop`, `run/resume`, `run/abandon` | `Run` |
| `GET events` | server-sent events, 4 pages at most (then 204: the page reads `run` from time to time): `run` (`Run`, on connection and at each change), `live` (`Live`, every second), `notice` (`Fault`) |
| `GET answer?id=`, `GET details?id=`, `GET trials` | `Answer`, `Details`, `[]Trial`; without id: the last one done |
| `POST launch?id=`, `POST launch/stop`, `GET launch` | `Launched` |
| `GET command?id=&shell=powershell\|cmd\|bash` | `{text}` |
| `POST shortcut?id=` | `{path}` |
| `GET export?id=&to=ollama\|lmstudio` | `Export` |
| `POST cleanup` `{ids, confirm}` | without `confirm`: the files that would go, `[]Present`; with it: done |
| `GET share?id=&kind=card\|problem&lang=` | `{text, url}`: masked text, and a prefilled GitHub form |
| `GET report` | `{text}`: the diagnostic file, masked. It takes some seconds, a minute at most |
| `POST report` | `{path}`: writes the last text given by `GET report` in Downloads, else on the desktop, else in the home folder |
| `GET settings`, `PUT settings` | `Settings` |
| `GET folder?path=` | `Folder`: free room of a folder for the models, or why it cannot do; without path, the folder in use |
| `GET pick` | `{can}`: a window to choose can open |
| `POST pick` `Ask` | `Picked`, when the user closes the window |
| `POST quit` | stops the program |

## Codes

A code is `<area>.<what>`: `engine.start`, `engine.offcard`, `engine.gibberish`, `engine.dies`, `engine.glibc`, `engine.macos` (`found`, `need`), `engine.intel` (a Mac with an Intel chip; `why` is `rosetta` when only the program is made for Intel), `engine.vcruntime`, `engine.download`, `engine.changed`, `model.memory`, `model.ram`, `model.slow`, `think.long` (the winner's thoughts would outlast the Full formula: measured without them), `model.long` (its questions would outlast the Full formula), `model.wrong`, `model.ctx`, `model.missing` (its file is gone), `model.download`, `model.forgets`, `model.cut`, `model.reach`, `disk.room`, `disk.full`, `disk.gone` (the disk of the folder is not plugged in), `pick.open` (a window is already open), `pick.failed`, `net.offline`, `instance.running`, `sandbox.off`, `think.off`, `trial.slept`, `trial.open`, `trial.running` (the model cannot be launched meanwhile), `trial.none`, `trial.nobody`, `trial.budget`, `trial.outdated`, `trial.missing` (no such trial, or none done), `tune.refused`, `store.newer`, `quality.poor` (the answer got fewer than half of the questions right), `card.unmonitored`, `card.unread` (the reading failed: there may be a card), `card.busy` (`card`, `used_mib`, `total_mib`, `programs`, `fits_mib` once it is free), `plan.empty`, `need.missing`, `path.wrong` (`why`: `absolute`, `network`, `missing`, `unreadable`, `unwritable`, `file`, `model`, `truncated`, `text`), `request.wrong` (`what`), `request.refused` (`why`), `session.needed`, `internal`. Every code has a sentence in `web/src/i18n/fr.json` and `en.json`, under `fault.<code>`; a test compares the two sides.
