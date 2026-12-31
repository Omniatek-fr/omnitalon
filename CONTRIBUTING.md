# Contributing

The most useful help now: run a trial on your PC and send the text of *Share my results* or of the *Diagnostic file*. AMD and Intel cards, and Macs, come first.

## Code

- Read [docs/architecture.md](docs/architecture.md): it is the contract between the packages.
- Build as the [README](README.md#build-from-source) says. `go run ./tools/assets` and the build of `web/` come first.
- Before a pull request: `go vet ./...`, `GOOS=windows go vet ./...`, `GOOS=darwin GOARCH=arm64 go vet ./...`, `go test ./...`, and `npm test` in `web/`.
- After a change of the interface: `npm run shots`, then `node tools/journey.cjs <omnitalon program>` in `web/`. The second one goes through the whole demo in a real browser. Both need Playwright.
- Go returns codes and numbers. Every sentence is in `web/src/i18n/fr.json` and `en.json`; a test compares the codes of the Go sources with them.
- `CGO_ENABLED=0`, Windows and Linux on x64, macOS on arm64. A new dependency needs a good reason, and its line in [THIRD_PARTY.md](THIRD_PARTY.md).
- A value that cannot be read is -1. A failure of the program or of the PC never counts against a model. The program deletes and stops only what it created.
- Tests prove a behavior or a real risk, no more.

## Questions

[docs/bank.md](docs/bank.md) explains how to write a question. `omnitalon bank-check --file <file>` checks it, and `omnitalon try --questions-only` asks the whole bank to a model. Do not copy questions from existing tests.

## License

Contributions are under the [MIT license](LICENSE).
