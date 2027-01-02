# 共通のターゲット(training-pfe-workshop の開発環境ガイド 3.4)。
# CI(GitHub Actions と Tekton)も、このターゲットを呼ぶだけにする。
SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

APP_NAME := loan-notification-service

# イメージの push 先(例: docker.io/<namespace>)。空のときは push せず、ローカルの Docker にだけ作る
REGISTRY ?=
IMAGE_TAG ?= sha-$(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
# このコミットの時刻。イメージのラベルに入れる(DORA メトリクスの「変更のリードタイム」で、デプロイまでの時間を測るため。Ch9)
COMMITTED_AT := $(shell git log -1 --format=%cI 2>/dev/null)
# タグ v1.2.3 を付けたコミットでは 1.2.3。make release-image で、このコミットのイメージ(IMAGE_TAG)に追加するタグ
RELEASE_TAG := $(patsubst v%,%,$(shell git describe --tags --exact-match --match 'v[0-9]*.[0-9]*.[0-9]*' 2>/dev/null))
# crane(イメージにタグを追加する)。バージョンは training-pfe-workshop の versions.env に合わせる
CRANE_VERSION := v0.22.1
CRANE := $(CURDIR)/bin/crane-$(CRANE_VERSION)

# イメージの検査と署名の道具。バージョンは training-pfe-workshop の versions.env に合わせる
TRIVY_VERSION := v0.77.0
SYFT_VERSION := v1.58.0
COSIGN_VERSION := v3.1.7
SONAR_SCANNER_VERSION := 8.5.0.16571
TRIVY := $(CURDIR)/bin/trivy-$(TRIVY_VERSION)
SYFT := $(CURDIR)/bin/syft-$(SYFT_VERSION)
COSIGN := $(CURDIR)/bin/cosign-$(COSIGN_VERSION)
SONAR_SCANNER := $(CURDIR)/bin/sonar-scanner-$(SONAR_SCANNER_VERSION)/bin/sonar-scanner
# 検査と署名の対象。REGISTRY が空のときは、ローカルの Docker にあるイメージ
SCAN_IMAGE = $(if $(strip $(REGISTRY)),$(REGISTRY)/,ko.local/)$(APP_NAME):$(IMAGE_TAG)
SCAN_SEVERITY ?= CRITICAL
SBOM := $(CURDIR)/bin/sbom.cdx.json
SIGNING_CONFIG := $(CURDIR)/bin/signing-config.json
# HTTP のレジストリなど、追加の引数が要るときに使う(例: COSIGN_ARGS=--allow-http-registry CRANE_ARGS=--insecure)
COSIGN_ARGS ?=
CRANE_ARGS ?=

KAFKA_TOPIC := loan-application-events
COMPOSE := docker compose

# 開発ツール。バージョンは training-pfe-workshop の versions.env に合わせる
LOCALBIN := $(CURDIR)/bin
GOLANGCI_LINT_VERSION := v2.15.0
KO_VERSION := v0.19.1
GOLANGCI_LINT := $(LOCALBIN)/golangci-lint-$(GOLANGCI_LINT_VERSION)
KO := $(LOCALBIN)/ko-$(KO_VERSION)

##@ ビルドとテスト

.PHONY: help
help: ## ターゲットの一覧を表示する
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z0-9_-]+:.*##/ { printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n%s\n", substr($$0, 5) }' $(MAKEFILE_LIST)

.PHONY: build
build: ## コンパイル(bin/ に実行ファイルを作る)
	mkdir -p $(LOCALBIN)
	go build -trimpath -o $(LOCALBIN)/ ./cmd/...

.PHONY: test
test: ## 単体テスト
	go test -cover ./...

.PHONY: lint
lint: $(GOLANGCI_LINT) ## 静的解析とフォーマットのチェック(go vet、golangci-lint)
	go vet ./...
	$(GOLANGCI_LINT) run ./...
	$(GOLANGCI_LINT) fmt --diff ./...

.PHONY: fmt
fmt: $(GOLANGCI_LINT) ## フォーマットの自動修正(gofmt、goimports)
	$(GOLANGCI_LINT) fmt ./...

.PHONY: run
run: ## アプリをローカルで起動する(http://localhost:8083。ソースを変えたら起動し直す)
	FLAGD_HOST=localhost go run ./cmd/$(APP_NAME)

.PHONY: sonar
sonar: $(SONAR_SCANNER) ## ソースコードを解析し、SonarQube の基準(Quality Gate)を満たさなければ失敗する(SONAR_HOST_URL と SONAR_TOKEN を環境変数で渡す)
	@test -n "$${SONAR_HOST_URL:-}" && test -n "$${SONAR_TOKEN:-}" || { echo "SONAR_HOST_URL と SONAR_TOKEN を環境変数で指定してください(training-pfe-workshop の docs/extra/04-sonarqube.md)" >&2; exit 1; }
	$(SONAR_SCANNER)

.PHONY: image
image: $(KO) ## コンテナイメージを作る(ko)。REGISTRY を指定すると push する
ifeq ($(strip $(REGISTRY)),)
	$(KO) build --local --base-import-paths --image-label platform.example.com/committed-at=$(COMMITTED_AT) --tags $(IMAGE_TAG) ./cmd/$(APP_NAME)
else
	KO_DOCKER_REPO=$(REGISTRY) $(KO) build --base-import-paths --image-label platform.example.com/committed-at=$(COMMITTED_AT) --tags $(IMAGE_TAG) ./cmd/$(APP_NAME)
endif

##@ サプライチェーン(イメージの検査と署名)

.PHONY: scan
scan: $(TRIVY) ## イメージの脆弱性を調べる(Trivy)。SCAN_SEVERITY の重大度で、直し方のあるものがあれば失敗する
	$(TRIVY) image --scanners vuln --severity $(SCAN_SEVERITY) --ignore-unfixed --exit-code 1 --no-progress $(SCAN_IMAGE)

.PHONY: sbom
sbom: $(SYFT) ## SBOM(イメージに入っている部品の一覧)を $(SBOM) に作る(Syft、CycloneDX 形式)
	$(SYFT) scan $(if $(strip $(REGISTRY)),registry,docker):$(SCAN_IMAGE) --output cyclonedx-json=$(SBOM) --quiet

# 鍵は、環境変数 COSIGN_PRIVATE_KEY(中身)と COSIGN_PASSWORD で渡す。
# 署名の設定(SIGNING_CONFIG)は空にする。公開の透明性ログ(Rekor)に、イメージの名前などを記録しないため
.PHONY: sign
sign: $(CRANE) $(COSIGN) ## push したイメージに署名し、署名した SBOM を付ける(cosign)。鍵が無ければ何もしない(REGISTRY を指定する)
	@test -n "$(REGISTRY)" || { echo "REGISTRY=<push 先>(例: docker.io/<namespace>)を指定してください" >&2; exit 1; }
	@if [[ -z "$${COSIGN_PRIVATE_KEY:-}" ]]; then \
	  echo "警告: 署名の鍵(COSIGN_PRIVATE_KEY)が無いので、署名しません(training-pfe-workshop の make signing-key で登録します)"; \
	  exit 0; \
	fi; \
	$(MAKE) --no-print-directory sbom; \
	image="$(REGISTRY)/$(APP_NAME)@$$($(CRANE) digest $(CRANE_ARGS) $(SCAN_IMAGE))"; \
	$(COSIGN) signing-config create --out $(SIGNING_CONFIG); \
	echo "署名する: $$image"; \
	$(COSIGN) sign --yes --key env://COSIGN_PRIVATE_KEY --signing-config $(SIGNING_CONFIG) $(COSIGN_ARGS) "$$image"; \
	$(COSIGN) attest --yes --key env://COSIGN_PRIVATE_KEY --signing-config $(SIGNING_CONFIG) $(COSIGN_ARGS) \
	  --type cyclonedx --predicate $(SBOM) "$$image"

##@ リリース

.PHONY: release-image
release-image: $(CRANE) ## このコミットのイメージ(sha-<短い SHA>)にバージョンのタグを追加する。作り直さない(タグ v1.2.3 のコミットで、REGISTRY を指定する)
	@test -n "$(REGISTRY)" || { echo "REGISTRY=<push 先>(例: docker.io/<namespace>)を指定してください" >&2; exit 1; }
	@test -n "$(RELEASE_TAG)" || { echo "タグ v<x.y.z> を付けたコミットで実行してください" >&2; exit 1; }
	$(CRANE) tag $(REGISTRY)/$(APP_NAME):$(IMAGE_TAG) $(RELEASE_TAG)

.PHONY: print-version
print-version: ## このコミットのイメージのタグを表示する(タグ v1.2.3 のコミットでは 1.2.3)。CI が環境の更新に使う
	@echo $(or $(RELEASE_TAG),$(IMAGE_TAG))

.PHONY: clean
clean: ## ビルドの成果物と開発ツールを消す
	rm -rf $(LOCALBIN)

$(GOLANGCI_LINT):
	mkdir -p $(LOCALBIN)
	GOBIN=$(LOCALBIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	mv $(LOCALBIN)/golangci-lint $@

$(KO):
	mkdir -p $(LOCALBIN)
	GOBIN=$(LOCALBIN) go install github.com/google/ko@$(KO_VERSION)
	mv $(LOCALBIN)/ko $@

##@ 依存サービス(compose.yaml)

.PHONY: deps-up
deps-up: ## 依存サービスを起動し、Kafka のトピックを作る
	$(COMPOSE) up -d --wait
	$(COMPOSE) exec kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 \
	  --create --if-not-exists --topic $(KAFKA_TOPIC) --partitions 1 --replication-factor 1

.PHONY: deps-down
deps-down: ## 依存サービスを停止し、データも消す
	$(COMPOSE) down -v

.PHONY: deps-ps
deps-ps: ## 依存サービスの状態を表示する
	$(COMPOSE) ps

.PHONY: deps-logs
deps-logs: ## 依存サービスのログを表示する(Ctrl+C で終了)
	$(COMPOSE) logs -f

.PHONY: kafka-consume
kafka-consume: ## Kafka のイベントを先頭から表示する(Ctrl+C で終了)
	$(COMPOSE) exec kafka /opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server localhost:9092 \
	  --topic $(KAFKA_TOPIC) --from-beginning --formatter-property print.headers=true

.PHONY: kafka-publish
kafka-publish: ## Kafka にイベントを送る(例: make kafka-publish EVENT=dev/events/hello.txt)
	@test -n "$(EVENT)" || { echo "EVENT=<ファイル> を指定してください" >&2; exit 1; }
	$(COMPOSE) exec -T kafka /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server localhost:9092 \
	  --topic $(KAFKA_TOPIC) --reader-property parse.headers=true < $(EVENT)

$(CRANE):
	mkdir -p $(dir $@)
	arch=$$(uname -m | sed -e 's/aarch64/arm64/'); \
	  curl -fsSL "https://github.com/google/go-containerregistry/releases/download/$(CRANE_VERSION)/go-containerregistry_$$(uname -s)_$$arch.tar.gz" \
	  | tar -xz -C $(dir $@) crane
	mv $(dir $@)crane $@

$(TRIVY):
	mkdir -p $(dir $@)
	arch=$$(uname -m | sed -e 's/x86_64/64bit/' -e 's/aarch64/ARM64/'); \
	  curl -fsSL "https://github.com/aquasecurity/trivy/releases/download/$(TRIVY_VERSION)/trivy_$(TRIVY_VERSION:v%=%)_$$(uname -s)-$$arch.tar.gz" \
	  | tar -xz -C $(dir $@) trivy
	mv $(dir $@)trivy $@

$(SYFT):
	mkdir -p $(dir $@)
	arch=$$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/'); \
	  curl -fsSL "https://github.com/anchore/syft/releases/download/$(SYFT_VERSION)/syft_$(SYFT_VERSION:v%=%)_$$(uname -s | tr '[:upper:]' '[:lower:]')_$$arch.tar.gz" \
	  | tar -xz -C $(dir $@) syft
	mv $(dir $@)syft $@

$(COSIGN):
	mkdir -p $(dir $@)
	arch=$$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/'); \
	  curl -fsSLo $@.tmp "https://github.com/sigstore/cosign/releases/download/$(COSIGN_VERSION)/cosign-$$(uname -s | tr '[:upper:]' '[:lower:]')-$$arch"
	chmod +x $@.tmp
	mv $@.tmp $@

# Java の実行環境も入っている配布物を使う(Java が無い環境でも動くように)
$(SONAR_SCANNER):
	mkdir -p $(CURDIR)/bin
	arch=$$(uname -m | sed -e 's/x86_64/x64/'); \
	  curl -fsSLo $(CURDIR)/bin/sonar-scanner.zip "https://binaries.sonarsource.com/Distribution/sonar-scanner-cli/sonar-scanner-cli-$(SONAR_SCANNER_VERSION)-linux-$$arch.zip"; \
	  unzip -q -o -d $(CURDIR)/bin $(CURDIR)/bin/sonar-scanner.zip; \
	  mv $(CURDIR)/bin/sonar-scanner-$(SONAR_SCANNER_VERSION)-linux-$$arch $(CURDIR)/bin/sonar-scanner-$(SONAR_SCANNER_VERSION)
