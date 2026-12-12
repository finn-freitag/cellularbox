.PHONY: all web build test lint apk clean

VERSION ?= dev

all: build

web:
	cd web && npm ci && npm run build

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/finn-freitag/cellularbox/internal/version.Version=$(VERSION)" -o cellularbox ./cmd/cellularbox

test:
	go test -race ./...

lint:
	go vet ./...
	cd web && npm run typecheck

apk:
	cd android && ./gradlew assembleRelease --no-daemon

clean:
	rm -f cellularbox
	rm -rf web/dist internal/webui/dist/*
	touch internal/webui/dist/.gitkeep
