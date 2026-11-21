.PHONY: build
build:
	go build -o mackerel-plugin-smart

.PHONY: test
test:
	go test -v ./...

.PHONY: lint
lint:
	go vet ./...
