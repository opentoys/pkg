.PHONY: build

build:
	go build -trimpath -ldflags="-s -w" -o server.bin cmd/main.go

buildmini:
	make build && upx server.bin
