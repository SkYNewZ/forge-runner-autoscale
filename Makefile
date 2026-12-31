.PHONY: verify demo
verify:
	go vet ./...
	go test -race ./...
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o /dev/null ./cmd/autoscale
demo:
	RUN_MODE=demo go run ./cmd/autoscale
