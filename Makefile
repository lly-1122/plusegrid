.PHONY: all build-web build-server build-agent build-agent-linux-amd64 build-agent-linux-arm64 build-agent-windows-amd64 test vet clean

VERSION ?= v1.1.1
LDFLAGS := -s -w -X github.com/pulsegrid/pulsegrid/internal/version.Version=$(VERSION)

all: build-web build-server build-agent

build-web:
	cd web && npm ci && npm run build
	rm -rf internal/webui/dist && mkdir -p internal/webui/dist
	cp -r web/dist/* internal/webui/dist/

build-server:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/pulsegrid-server ./cmd/pulsegrid-server

build-agent:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/pulsegrid-agent ./cmd/pulsegrid-agent

build-agent-linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/pulsegrid-agent-linux-amd64 ./cmd/pulsegrid-agent

build-agent-linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/pulsegrid-agent-linux-arm64 ./cmd/pulsegrid-agent

build-agent-windows-amd64:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/pulsegrid-agent-windows-amd64.exe ./cmd/pulsegrid-agent

test:
	go vet ./...
	go test -count=1 ./...

clean:
	rm -rf bin/ internal/webui/dist/*
	touch internal/webui/dist/.gitkeep
