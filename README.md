# training-pfe-loan-notification-service

与信審査アプリ: 審査結果の通知 (Go)

> **現在は Hello World の段階です。** 開発環境が動くことと、依存サービスに接続できることを確かめるための最小限のコードだけが入っています。審査結果の通知は、これから実装します。

| 項目 | 内容 |
|---|---|
| 言語 | Go 1.27(標準ライブラリの `net/http`。Dapr を使うときは Dapr の Go SDK の HTTP サーバー) |
| アプリのポート | 8083 |
| 依存サービス | Kafka(イベントの受信)、Mailpit(メール送信の模擬)、flagd(機能フラグ) |
| Dapr(Ch7) | `LOAN_MESSAGING=dapr` で、Kafka から直接ではなく Dapr の pub/sub からイベントを受け取る(Dapr の Go SDK。購読はコードに書く) |
| イメージのビルド | ko |
| カタログ(Backstage) | `catalog-info.yaml`(サービスと API の情報)と `api/openapi.yaml`(API の定義)。API を変えるときは、一緒に変える |

## 開発環境

標準の開発環境は「Windows の VS Code から Remote-SSH で RHEL 10 のサーバーにつなぎ、その上で Dev Container を動かす」構成です。PC とサーバーの準備は、`training-pfe-workshop` リポジトリの開発環境ガイド(`docs/dev-environment/`)の 1章と 2章を参照してください。この README では、このリポジトリに固有の手順を説明します。

### 1. クローンして Dev Container で開く

サーバーの上でクローンします(`GH_OWNER` は開発環境ガイドの 3.1 で設定した Owner)。

```bash
cd ~/work
gh repo clone "$GH_OWNER/training-pfe-loan-notification-service"
```

1. VS Code で **File → Open Folder...** を選び、`~/work/training-pfe-loan-notification-service` を開きます。
2. 通知の **Reopen in Container** をクリックします(またはコマンドパレットから **Dev Containers: Reopen in Container**)。
3. 初回はイメージの取得、ツールのインストール、`.devcontainer/post-create.sh`(kind のインストールなど)の実行で数分かかります。Go の拡張機能が gopls などのツールのインストールを求めたら、**Install All** をクリックします。

VS Code のターミナル(コンテナの中)で、ツールが使えることを確認します。

```bash
go version               # go1.27.x
docker version           # Client と Server の両方が表示される(サーバーの Docker Engine を使っている)
docker compose version
kubectl version --client
helm version
kind version
gh auth status           # サーバーでのログインが引き継がれている
```

### 2. ビルドと単体テスト

```bash
make help    # ターゲットの一覧
make build   # bin/loan-notification-service を作る
make test    # 単体テスト(go test)
make lint    # go vet と golangci-lint。フォーマットの指摘があれば make fmt で直す
```

初回の `make lint` は、golangci-lint を `bin/` にインストールするので時間がかかります。Go の module は Docker の volume(`pfe-go-mod-cache`。Go のリポジトリで共通)に保存されるので、コンテナを作り直しても再取得しません。

| テスト | 内容 |
|---|---|
| `internal/telemetry` | 送り先の環境変数が無いときは記録しないこと、あるときは終了のときに残りを送ること |
| `internal/server` | HTTP のハンドラー(`net/http/httptest`) |
| `internal/event` | イベントを受け取り、通知を送ること。Kafka は `kfake`(franz-go に含まれる、メモリ上で動く Kafka の模擬)を使う。Dapr は、サイドカーの代わりに CloudEvents(structured モード)を HTTP で送り、処理の結果(SUCCESS / DROP / RETRY)を確認する |
| `internal/feature` | 機能フラグの評価。flagd の代わりに OpenFeature のメモリ上のプロバイダーを使う |
| `internal/mail` | 日本語の件名と本文を含むメールの組み立て |

Kafka のテストに Testcontainers を使わないのは、testcontainers-go の Kafka モジュールが `apache/kafka` のイメージに対応していないためです。Docker が無くても動き、数秒で終わります。

### 3. ローカルで起動して API を呼ぶ

```bash
make deps-up   # Kafka、Mailpit、flagd を起動し、Kafka のトピック loan-application-events を作る
make deps-ps   # Kafka と Mailpit が (healthy) になっていることを確認する(flagd はヘルスチェックが無いので running)
make run       # http://localhost:8083 で起動する(ソースを変えたら Ctrl+C で止めて起動し直す)
```

別のターミナルで API を呼びます。VS Code で `api/hello.http` を開き、**Send Request** をクリックしても同じです。

```bash
curl -s http://localhost:8083/hello
# {"service":"loan-notification-service","message":"Hello, World"}

curl -s http://localhost:8083/healthz
# {"status":"UP"}
```

Kafka にイベントを送り、アプリがメールを送ることを確認します。

```bash
make kafka-publish EVENT=dev/events/hello.txt    # アプリのログに "notification sent" と出る
curl -s http://localhost:8025/api/v1/messages   # Mailpit が受け取ったメールの一覧(JSON)
```

Mailpit の画面(受信したメールの一覧)は、PC のブラウザで 8025 を開いて確認します(下の「PC のブラウザで開く」を参照)。件名が「与信審査アプリからのお知らせ」のメールが届いています。

機能フラグ(OpenFeature)も試せます。`dev/flags/flags.json` の `notificationsEnabled` の `defaultVariant` を `disabled` にして保存してから、もう一度 `make kafka-publish` を実行すると、メールは送られず、ログに `notification skipped` と出ます。アプリと flagd の再起動は要りません。

終わったら停止します。依存サービスのデータは消えます。

```bash
make deps-down
```

### 4. コンテナイメージを作る

```bash
make image                      # ko でイメージを作り、サーバーの Docker に入れる(push しない)
docker images ko.local/loan-notification-service
```

初回は ko を `bin/` にインストールします。タグは `sha-<コミットの短い SHA>` です。ko は Dockerfile を使わずに、Go のバイナリをベースイメージ(既定は `cgr.dev/chainguard/static`)に載せてイメージを作ります。作ったイメージは次のように起動できます。

```bash
docker run --rm --network=host ko.local/loan-notification-service:sha-<SHA>
```

`REGISTRY` を指定すると、そのレジストリに push します(例: `make image REGISTRY=docker.io/<namespace>`)。事前に `docker login` が必要です。勉強会では CI が push するので、手元で push する必要はありません。

イメージには、コミットの時刻のラベル(`platform.example.com/committed-at`)を付けます。コミットから環境に出るまでの時間(DORA メトリクスの「変更のリードタイム」。Ch9)を測るためです。

### PC のブラウザで開く

Dev Container の中で起動したアプリ(8083)と Mailpit の画面(8025)は、VS Code が PC に転送します。**PORTS** ビューで転送先のアドレスを確認し、ブラウザで開いてください。

## make のターゲット

| ターゲット | 内容 |
|---|---|
| `make help` | ターゲットの一覧を表示する |
| `make build` | コンパイル(`go build`。`bin/` に実行ファイルを作る) |
| `make test` | 単体テスト(`go test ./...`) |
| `make lint` / `make fmt` | 静的解析とフォーマットのチェック / 自動修正(go vet、golangci-lint) |
| `make run` | アプリをローカルで起動する(`go run`) |
| `make image` | コンテナイメージを作る(ko)。`REGISTRY` を指定すると push する |
| `make scan` | イメージの脆弱性を調べる(Trivy)。直し方のある CRITICAL があれば失敗する。基準は `SCAN_SEVERITY` で変えられる(例: `SCAN_SEVERITY=HIGH,CRITICAL`) |
| `make sbom` / `make sign` | SBOM(イメージに入っている部品の一覧)を `bin/sbom.cdx.json` に作る(Syft)/ push したイメージに署名し、SBOM を付ける(cosign)。どちらも `training-pfe-workshop` の `docs/extra/03-supply-chain.md` |
| `make sonar` | ソースコードを SonarQube で解析する。`SONAR_HOST_URL` と `SONAR_TOKEN` を環境変数で渡す(`training-pfe-workshop` の `docs/extra/04-sonarqube.md`) |
| `make release-image` / `make print-version` | タグ `v1.2.3` のコミットで、このコミットのイメージ(`sha-<短い SHA>`)に `1.2.3` のタグを追加する(作り直さない)/ このコミットのイメージのタグを表示する。どちらも CI が使う(`training-pfe-workshop` の Ch4-4) |
| `make clean` | `bin/`(実行ファイルと開発ツール)を消す |
| `make deps-up` / `make deps-down` | 依存サービス(`compose.yaml`)の起動と停止 |
| `make deps-ps` / `make deps-logs` | 依存サービスの状態とログ |
| `make kafka-consume` / `make kafka-publish EVENT=<ファイル>` | Kafka のイベントの表示と送信 |

`make conformance`(API の conformance テスト)は、OpenAPI の定義を作るときに追加します。

## ディレクトリ構成

```
.devcontainer/                  Dev Container の定義と、初回に実行するスクリプト
api/                            動作確認用の .http ファイル(今後 OpenAPI の定義も置く)
cmd/loan-notification-service/  main パッケージ(起動と終了の処理)
dev/events/                     Kafka に送るサンプルのイベント
dev/flags/                      flagd のフラグの定義(ローカル用)
internal/event/                 イベントの受信(Kafka から直接、または Dapr の pub/sub から)
internal/feature/               機能フラグ(OpenFeature)
internal/mail/                  メールの送信(SMTP)
internal/server/                HTTP のハンドラー
internal/telemetry/             トレース(OpenTelemetry)の設定
.golangci.yml                   golangci-lint の設定
compose.yaml                    ローカルの依存サービス
Makefile                        共通のターゲット(CI も同じターゲットを呼ぶ)
```

Go の module のパスは `training-pfe/loan-notification-service` です。GitHub の Owner に依存しないように、ホスト名を含めていません(このリポジトリをほかのリポジトリから import することはない前提)。

## 設定

| 設定 | 既定値 | 上書きする環境変数 |
|---|---|---|
| ポート | `8083` | `PORT` |
| Kafka の接続先(カンマ区切り) | `localhost:9092` | `KAFKA_BOOTSTRAP_SERVERS` |
| イベントを受け取るトピック | `loan-application-events` | `LOAN_EVENTS_TOPIC` |
| SMTP サーバー | `localhost:1025`(Mailpit) | `SMTP_ADDR` |
| メールの差出人 / 宛先 | `loan-screening@example.com` / `applicant@example.com` | `MAIL_FROM` / `MAIL_TO` |
| イベントの受け取り方 | `kafka`(Kafka から直接)。`dapr` では Dapr の pub/sub から HTTP(`POST /dapr/events/hello`)で受け取る | `LOAN_MESSAGING` |
| Dapr の pub/sub(Component)の名前 | `loan-pubsub` | `DAPR_PUBSUB_NAME` |
| トレースの送り先(OTLP/HTTP。Ch9) | 無し(トレースを記録しない)。クラスターでは OpenTelemetry Operator が設定する | `OTEL_EXPORTER_OTLP_ENDPOINT` |
| flagd の接続先 | 無し(フラグはすべて既定値)。`make run` は `localhost` を指定する | `FLAGD_HOST` / `FLAGD_PORT`(既定 8013) |

機能フラグ:

| フラグ | 既定値 | 内容 |
|---|---|---|
| `notificationsEnabled` | `true` | `false` のときは、通知のメールを送らない(受け取ったことだけをログに出す) |

`LOAN_MESSAGING=dapr` は、Dapr のサイドカーと一緒に動かすためのものです。ローカルでは使わず、KinD で確かめます(`training-pfe-workshop` の Ch7-1)。Dapr のサイドカーは起動のときに `GET /dapr/subscribe` で購読の定義(pub/sub、トピック、CloudEvents の type で絞る規則)を読みます。

## バージョン

ツールとイメージのバージョンは `training-pfe-workshop` の `versions.env` に合わせています。変えるときは、次のファイルをそろえて更新してください。

| 対象 | ファイル |
|---|---|
| Go(必要な最低のバージョン) | `go.mod` |
| golangci-lint、ko | `Makefile` |
| Go の Dev Container のイメージ、kubectl、Helm、GitHub CLI | `.devcontainer/devcontainer.json` |
| kind | `.devcontainer/post-create.sh` |
| Kafka、Mailpit、flagd | `compose.yaml` |
| Dapr の Go SDK(クラスターの Dapr とマイナーバージョンをそろえる) | `go.mod` |

## トラブルシューティング

| 症状 | 原因と対処 |
|---|---|
| `make run` で `address already in use` | 8083 を使うアプリがすでに動いている。`ss -ltnp \| grep 8083` で確認する |
| `make deps-up` で `port is already allocated` | 別のリポジトリの依存サービスが動いている。そのリポジトリで `make deps-down` を実行する |
| `make image` が `Cannot connect to the Docker daemon` で失敗する | コンテナの中で `docker ps` が動くか確認する。動かない場合は、サーバーのユーザーが `docker` グループに入っているか確認する(開発環境ガイド 2.4) |
