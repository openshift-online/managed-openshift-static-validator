# Makefile for mosv (Managed OpenShift Static Validator)

# Variables
BINARY_NAME=mosv
MAIN_PATH=./cmd/mosv
BUILD_DIR=bin
VERSION?=$(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT_SHA?=$(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_DATE?=$(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS=-ldflags "-X main.Version=${VERSION} -X main.CommitSHA=${COMMIT_SHA} -X main.BuildDate=${BUILD_DATE}"

# Go related variables
GOBASE=$(shell pwd)
GOBIN=$(GOBASE)/$(BUILD_DIR)
GOOS?=$(shell go env GOOS)
GOARCH?=$(shell go env GOARCH)

.PHONY: all build clean test lint fmt vet tidy help install deps

# Default target
all: build

# Build the binary
build:
	@echo "Building ${BINARY_NAME} for ${GOOS}/${GOARCH}..."
	@mkdir -p ${BUILD_DIR}
	GOOS=${GOOS} GOARCH=${GOARCH} go build ${LDFLAGS} -o ${BUILD_DIR}/${BINARY_NAME} ${MAIN_PATH}

# Install dependencies
deps:
	@echo "Installing dependencies..."
	go mod download
	go mod verify

# Tidy dependencies
tidy:
	@echo "Tidying dependencies..."
	go mod tidy

# Run tests
test:
	@echo "Running tests..."
	go test -v ./...

# Run tests with coverage
test-coverage:
	@echo "Running tests with coverage..."
	go test -v -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Run linter (requires golangci-lint to be installed)
lint:
	@echo "Running linter..."
	@command -v golangci-lint >/dev/null 2>&1 || { \
		echo "golangci-lint is required but not installed."; \
		echo "Install it from https://golangci-lint.run/usage/install/"; \
		exit 1; \
	}
	golangci-lint run

# Format code
fmt:
	@echo "Formatting code..."
	go fmt ./...

# Vet code
vet:
	@echo "Vetting code..."
	go vet ./...

# Run all checks
check: fmt vet lint test
	@echo "All checks completed successfully!"

# Clean build artifacts
clean:
	@echo "Cleaning..."
	rm -rf ${BUILD_DIR}
	rm -f coverage.out coverage.html

# Install the binary to GOPATH/bin or /usr/local/bin
install: build
	@echo "Installing ${BINARY_NAME}..."
	@if [ -n "${GOPATH}" ]; then \
		cp ${BUILD_DIR}/${BINARY_NAME} ${GOPATH}/bin/; \
		echo "Installed to ${GOPATH}/bin/${BINARY_NAME}"; \
	else \
		sudo cp ${BUILD_DIR}/${BINARY_NAME} /usr/local/bin/; \
		echo "Installed to /usr/local/bin/${BINARY_NAME}"; \
	fi

# Cross-compile for multiple platforms
build-all:
	@echo "Building for multiple platforms..."
	@mkdir -p ${BUILD_DIR}
	GOOS=linux GOARCH=amd64 go build ${LDFLAGS} -o ${BUILD_DIR}/${BINARY_NAME}-linux-amd64 ${MAIN_PATH}
	GOOS=linux GOARCH=arm64 go build ${LDFLAGS} -o ${BUILD_DIR}/${BINARY_NAME}-linux-arm64 ${MAIN_PATH}
	GOOS=darwin GOARCH=amd64 go build ${LDFLAGS} -o ${BUILD_DIR}/${BINARY_NAME}-darwin-amd64 ${MAIN_PATH}
	GOOS=darwin GOARCH=arm64 go build ${LDFLAGS} -o ${BUILD_DIR}/${BINARY_NAME}-darwin-arm64 ${MAIN_PATH}
	GOOS=windows GOARCH=amd64 go build ${LDFLAGS} -o ${BUILD_DIR}/${BINARY_NAME}-windows-amd64.exe ${MAIN_PATH}
	@echo "Built binaries:"
	@ls -la ${BUILD_DIR}/

# Development setup
dev-setup: deps
	@echo "Setting up development environment..."
	@command -v golangci-lint >/dev/null 2>&1 || { \
		echo "Installing golangci-lint..."; \
		go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest; \
	}
	@echo "Development environment ready!"

# Run the binary (for quick testing)
run:
	@echo "Running ${BINARY_NAME}..."
	go run ${MAIN_PATH} $(ARGS)

# Show binary info
info: build
	@echo "Binary information:"
	@echo "  Name: ${BINARY_NAME}"
	@echo "  Version: ${VERSION}"
	@echo "  Commit: ${COMMIT_SHA}"
	@echo "  Build Date: ${BUILD_DATE}"
	@echo "  Size: $$(ls -lh ${BUILD_DIR}/${BINARY_NAME} | awk '{print $$5}')"
	@echo "  Location: ${BUILD_DIR}/${BINARY_NAME}"

# Show help
help:
	@echo "Available targets:"
	@echo "  all          - Build the binary (default)"
	@echo "  build        - Build the binary for current platform"
	@echo "  deps         - Install and verify dependencies"
	@echo "  tidy         - Tidy Go modules"
	@echo "  test         - Run tests"
	@echo "  test-coverage - Run tests with coverage report"
	@echo "  lint         - Run linter (requires golangci-lint)"
	@echo "  fmt          - Format code"
	@echo "  vet          - Vet code"
	@echo "  check        - Run all checks (fmt, vet, lint, test)"
	@echo "  clean        - Clean build artifacts"
	@echo "  install      - Install binary to system"
	@echo "  build-all    - Cross-compile for multiple platforms"
	@echo "  dev-setup    - Set up development environment"
	@echo "  run ARGS=... - Run the application with arguments"
	@echo "  info         - Show binary information"
	@echo "  help         - Show this help message"
	@echo ""
	@echo "Examples:"
	@echo "  make build                    # Build for current platform"
	@echo "  make GOOS=linux GOARCH=arm64  # Build for Linux ARM64"
	@echo "  make run ARGS='validate --help'  # Run with arguments"