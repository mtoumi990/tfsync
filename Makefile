BINARY_NAME ?= manager
IMG ?= terraform-state-bridge:latest
CONTROLLER_GEN ?= go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.17.2

.PHONY: build run test lint generate manifests docker-build

build:
	CGO_ENABLED=0 go build -o $(BINARY_NAME) ./cmd/main.go

run:
	go run ./cmd/main.go

test:
	go test -v -race ./...

lint:
	golangci-lint run ./...

generate:
	$(CONTROLLER_GEN) object paths="./api/..."

manifests:
	$(CONTROLLER_GEN) crd paths="./api/..." output:crd:artifacts:config=config/crd/bases
	$(CONTROLLER_GEN) rbac:roleName=terraform-state-bridge paths="./internal/controller/..." output:rbac:artifacts:config=config/rbac

docker-build:
	docker build -t $(IMG) .
