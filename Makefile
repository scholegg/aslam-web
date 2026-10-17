TAILWIND_VERSION := v4.3.3
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)

ifeq ($(UNAME_S),Darwin)
  TW_OS := macos
else
  TW_OS := linux
endif
ifeq ($(UNAME_M),arm64)
  TW_ARCH := arm64
else ifeq ($(UNAME_M),aarch64)
  TW_ARCH := arm64
else
  TW_ARCH := x64
endif
TAILWIND := tools/tailwindcss

.PHONY: css dev test build dist clean

$(TAILWIND):
	mkdir -p tools
	curl -sSfL -o $(TAILWIND) https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/tailwindcss-$(TW_OS)-$(TW_ARCH)
	chmod +x $(TAILWIND)

## css: gera web/static/css/app.css (o arquivo gerado é versionado)
css: $(TAILWIND)
	$(TAILWIND) -i assets/app.css -o web/static/css/app.css --minify

## dev: servidor local em http://127.0.0.1:8080 relendo templates do disco
dev: css
	go run ./cmd/aslam serve -dev -cookie-seguro=false -proxy=false -backup-manter 0

test:
	go vet ./...
	go test ./...

build: css
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/aslam ./cmd/aslam

## dist: binários estáticos para a VPS
dist: css test
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/aslam-linux-amd64 ./cmd/aslam
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/aslam-linux-arm64 ./cmd/aslam

clean:
	rm -rf bin dist
