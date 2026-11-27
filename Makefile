.PHONY: build test testacc docs lint
build:
	go build -o terraform-provider-pirs .
test:
	go test ./... -timeout 10m
# needs a test PIRS API on a local address: PIRS_ENDPOINT=http://127.0.0.1:<port>/api/v1 and PIRS_API_KEY
testacc:
	TF_ACC=1 go test ./internal/provider -run TestAcc -v -timeout 20m
docs:
	go generate ./...
lint:
	gofmt -l . && go vet ./...
