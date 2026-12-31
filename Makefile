# Every Go module in the repository: the root one and each example service.
MODULES := $(shell find . -name go.mod -not -path './.claude/*' -not -path '*/testdata/*' -not -path './.tmp/*' -exec dirname {} \; | sort)
VULN := $(CURDIR)/.tmp/govulncheck

.PHONY: check tidy lint vet test vuln test-integration

# check is what every pull request must pass. "make -j4 check" runs it in parallel.
check: tidy lint vet test vuln

tidy:
	@set -e; for m in $(MODULES); do echo "tidy $$m"; (cd $$m && go mod tidy -diff); done

lint:
	@set -e; for m in $(MODULES); do echo "lint $$m"; (cd $$m && golangci-lint run --allow-parallel-runners --config $(CURDIR)/.golangci.yml ./...); done

vet:
	@set -e; for m in $(MODULES); do echo "vet $$m"; (cd $$m && go vet -tags=integration ./...); done

test:
	@set -e; for m in $(MODULES); do echo "test $$m"; (cd $$m && go test -race ./...); done

vuln:
	@mkdir -p .tmp && go build -o $(VULN) golang.org/x/vuln/cmd/govulncheck
	@set -e; for m in $(MODULES); do echo "vuln $$m"; (cd $$m && $(VULN) ./...); done

# Needs Docker. Locally: DOCKER_CONTEXT=colima-brasa make test-integration
# CI runs the parts on separate machines. Together they are every package: "rest"
# is whatever the other two leave out.
PART := all
PACKAGES_all := ./...
PACKAGES_cli := ./cmd/brasa
PACKAGES_gate := ./internal/verify/...
PACKAGES_rest = $(shell go list ./... | grep -vE '/(cmd/brasa|internal/verify|internal/verify/.*)$$')
test-integration:
	$(if $(strip $(PACKAGES_$(PART))),,$(error no packages for PART=$(PART)))
	go test -race -tags=integration -timeout=15m $(PACKAGES_$(PART))
