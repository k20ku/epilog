.DEFAULT_GOAL := help
GOBIN := $(PWD)/tools/bin
CERT_DIR = $(HOME)/.epilog/cert
SPIFFE_HOST := epilog

.PHONY: gen
gen: buf ## Generate proto files
	buf generate

buf:
	@mkdir -p $(GOBIN)
	@GOBIN=$(GOBIN) go install github.com/bufbuild/buf/cmd/buf@v1.72.0

.PHONY: tests
tests: ## Test all
	go test --race -shuffle=on ./...

.PNONY: tools
tools: buf, golangci-lint

.PHONY: clean
clean: ## Clean 
	@rm -rf gen/* tools/*

$(CERT_DIR):
	@mkdir -p $(CERT_DIR)

.PHONY: gencert
gencert: $(CERT_DIR) gencert-root-ca gencert-ca gencert-server gencert-client ## Generate certificate at CERT_DIR. Default CERT_DIR is ${HOME}/.epilog/cert
	@echo CERT_DIR=$(CERT_DIR)

.PHONY: gencert-root-ca
gencert-root-ca:
	step certificate create "Root CA" $(CERT_DIR)/root-ca.pem $(CERT_DIR)/root-ca.key \
		--profile root-ca \
		--kty=OKP --curve=Ed25519 \
		--no-password --insecure \
		--force \

.PHONY: gencert-ca
gencert-ca:
	step certificate create \
		"Intermediate CA 1" \
		$(CERT_DIR)/ca.pem \
		$(CERT_DIR)/ca.key \
		--profile intermediate-ca \
		--ca $(CERT_DIR)/root-ca.pem \
		--ca-key $(CERT_DIR)/root-ca.key \
		--no-password --insecure \
		--force \

.PHONY: gencert-server
gencert-server:
	step certificate create \
		--profile leaf \
		"server" \
		$(CERT_DIR)/server.crt \
		$(CERT_DIR)/server.key \
		--not-after=8760h \
		--san localhost \
		--san 127.0.0.1 \
		--san spiffe://$(SPIFFE_HOST)/workload/server \
		--ca $(CERT_DIR)/ca.pem \
		--ca-key $(CERT_DIR)/ca.key \
		--no-password --insecure \
		--bundle -f \

.PHONY: gencert-client
gencert-client:
	step certificate create \
		--profile leaf \
		"Nobody Client" \
		$(CERT_DIR)/nobody-client.crt \
		$(CERT_DIR)/nobody-client.key \
		--not-after=8760h \
		--san spiffe://$(SPIFFE_HOST)/workload/nobody \
		--ca $(CERT_DIR)/ca.pem \
		--ca-key $(CERT_DIR)/ca.key \
		--no-password --insecure \
		--bundle -f \

	step certificate create \
		--profile leaf \
		"Root Client" \
		$(CERT_DIR)/admin-client.crt \
		$(CERT_DIR)/admin-client.key \
		--not-after=8760h \
		--san spiffe://$(SPIFFE_HOST)/workload/admin \
		--ca $(CERT_DIR)/ca.pem \
		--ca-key $(CERT_DIR)/ca.key \
		--no-password --insecure \
		--bundle -f \

# Code Quality
golangci-lint:
	@if [ ! -f "$(GOBIN)/golangci-lint" ]; then \
		@echo "installing golangci-lint"; \
		@curl -sSfL https://golangci-lint.run/install.sh | sh -s -- -b $(GOBIN) v2.15.0; \
	fi

.PHONY: fmt 
fmt: golangci-lint ## Format Code
	$(GOBIN)/golangci-lint fmt

.PHONY: lint
lint: golangci-lint ## Lint Code
	$(GOBIN)/golangci-lint run

.PHONY: check
check: fmt lint tests ## Check Code Quality

.PHONY: help 
help: ## Show options
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| sort \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'
