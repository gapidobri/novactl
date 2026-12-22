# The Wails CLI is pinned here: it has to match the Go version and the library.
WAILS = go run github.com/wailsapp/wails/v2/cmd/wails@v2.17.4

build:
	$(WAILS) build

dev:
	$(WAILS) dev

# Against a simulated wall
fake:
	NOVACTL_FAKE=1 $(WAILS) dev

check:
	cd frontend && npm run check
	cd .. && go vet ./... && go test ./...

.PHONY: build dev fake check
