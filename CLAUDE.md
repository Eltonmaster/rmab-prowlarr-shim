# rmab-prowlarr-shim

Go service that emulates the Prowlarr API for ReadMeABook and answers from NZBHydra2.

- **Read `DESIGN.md` first.** It is the contract: routes, JSON/XML shapes, link format, security rules.
- Work items live in `docs/workitems/`. Each one owns specific packages; edit only those.
  If a shared type, signature or route has to change, stop and report it instead.
- Go standard library only: never add a module to `go.mod`.
- No background goroutines, tickers or polling; stream NZBs, never buffer them whole.
- Never log query strings, API keys or Hydra download URLs.
- Before finishing: `gofmt -l .` prints nothing, `go vet ./...` and `go test ./...` pass.
- On Windows, Go lives in `C:\Program Files\Go\bin` (add it to PATH in Git Bash if `go` is missing).
