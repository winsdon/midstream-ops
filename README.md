<div align="center">

# midstream-ops

[![Go](https://img.shields.io/badge/Go-1.25-00ADD8.svg)](https://golang.org/)
[![Vue](https://img.shields.io/badge/Vue-3.4+-4FC08D.svg)](https://vuejs.org/)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16%2B-336791.svg)](https://www.postgresql.org/)
[![Docker](https://img.shields.io/badge/Docker-Ready-2496ED.svg)](https://www.docker.com/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

**AI API 中转站运营监控端 — 余额 / 成本 / 收益核算 / 稳定性盯盘**

</div>

## ⚠️ 重要提醒

- **📖 用途声明**：本项目是 [sub2api](https://github.com/Wei-Shaw/sub2api) 的**第三方独立监控端**，与 sub2api 官方无隶属关系，不修改也不代理其业务流量。
- **🔒 只读接入**：线上 sub2api Postgres 以只读账号 + DSN 强制 `default_transaction_read_only=on` 双保险接入，不写业务库。唯一的写操作是自动建号时通过 admin API 在本站建账号 / 绑分组（可不启用）。自身数据写在独立的 monitor 库。
- **🔑 凭据风险**：本系统存储上游供应商站点的登录凭据与客户 KYC 实名资料。**生产部署必须配置** **`MONITOR_CREDENTIALS_KEY`**，否则密码与身份证号明文落库。
- **⚖️ 免责声明**：本项目仅供技术学习与内部运营使用，作者不对因使用本项目导致的账户封禁、数据丢失或其他任何直接或间接损失承担责任。

## 项目概述

midstream-ops（代码内部标识 `sub2api-account-monitor`）是面向 AI API 中转站运营方的**独立监控端**：只读接入线上 sub2api 的 Postgres 拉取收益数据，模拟登录各上游供应商站点采集余额与实扣成本，两边对账算出真实利润，同时盯住上游链路的延迟与可用性。

它解决的是运营方最基本却最难回答的三个问题：

| 问题           | 本项目的回答                                                                               |
| ------------ | ------------------------------------------------------------------------------------ |
| **我到底赚不赚钱？** | 收益取本站实扣，成本取**上游 per-key 真实实扣**（不是推算），逐供应商 / 逐分组算利润。上游按各自计价单位记账，**统一按站点充值倍率折成人民币**再相减 |
| **上游还剩多少钱？** | 多平台多认证模式采集余额，阶梯退避防撞 WAF，低余额分级告警                                                      |
| **哪条链路在劣化？** | 真实流量被动统计 + 主动探测双口径，首字延迟为主视觉，六状态健康机                                                   |

单二进制交付（前端 embed），容器无状态 —— 自身数据存外部 PostgreSQL 的 monitor 库。

## 核心功能

- **分组鹈鹕测试** — 管理端「发起测试」弹窗里按归属分组挑本站已建档账号（可多选，直连各自上游地址）或手填地址 + Key，跑 Claude / GPT 生成水墨风鹈鹕骑车 HTML（可同时答糖果推理题，自动判分），账号列表显示 sub2api 当前状态且正常的排最前，主页面只留作品列表，预览 HTML/SVG 后发布；手填 Key 不落库，客户嵌入页按分组、模型和时间查看最新作品与历史。详见 [配置与使用说明](docs/PELICAN.md)。

- **仪表盘** — 今日收益 / 实扣成本 / 利润 / 请求数 / 新增用户 / 活跃用户总览，近 N 天趋势图与分组贡献榜，成本完整性告警
- **上游管理** — 显式关联账号；多平台（sub2api / new-api）多认证模式；余额采集与历史曲线；上游 per-key 成本明细（实扣 / 上游成本 / 折扣节省）；自营站标记与运营成本记账；**充值对账**（只对登记的充值：核对到账、按间隔比对理论余额，异常每日汇总，见[上游充值对账](#上游充值对账)）
- **收益统计** — 按供应商 / 按分组两维度聚合收益·成本·利润·请求数，可展开子账号明细，支持自定义日期范围
- **分组倍率** — 变更驱动快照追踪上游与本站分组倍率，展示涨跌幅与生效时长，含变更时间线
- **稳定性盯盘** — 被动统计（真实流量分位数）+ 主动探测（TTFT / 成功率）双口径，实时窗口下探到 5 分钟，六状态健康机；SLA 默认可排除 400/403/429/529（页面上可关）
- **模型检测** — 对上游 Claude 渠道做指纹检测：官方 Max 订阅号池 / 官方 API Key / AWS Bedrock / Kiro / Vertex / 包装伪装六选一，并给出独立的「后端是不是真 Claude」真实性评分，历史留痕可对照（原智商测试已并入鹈鹕测试）
- **授信台账** — 客户垫付应收的人工台账，只追加分录、记错走冲正，敞口分级告警；KYC 实名资料加密落库，支持客户自助填报 + 审核流
- **生图 / 生视频** — 嵌入 sub2api 的自助生成页：文生图 / 图生图 / 文生视频 / 图生视频，用用户自己的 Key 调网关，提交前展示按分组定价与倍率折算的预估费用，视频强制二次确认（提交即扣费不退款）；产物转存 Cloudflare R2，刷新页面后仍可查看与预览
- **系统设置** — per-provider 错峰调度（热更新免重启）、余额与倍率预警、钉钉 / 飞书 / Telegram / 邮件通知渠道（卡片消息带可点击链接；上游与授信客户可单独指定渠道）

<details>
<summary><b>展开各模块完整能力清单</b></summary>

| 模块         | 说明                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **仪表盘**    | 今日收益 / 实扣成本 / 利润 / 请求数 / 新增用户（区间内注册，含已删除）/ 活跃用户（区间内有请求的去重用户），近 N 天收益·成本·利润趋势图；分组贡献榜（Top6 横向条形 + Top3 集中度占比）；成本不完整时利润卡标 ⚠ |
| **上游管理**   | **显式关联账号**（按站点地址归组多选，支持按账号名 / 平台 / 站点地址 / 归属站点 / ID 搜索与「全选本组」；或按账号名【】前缀批量建站顺带关联）；CRUD；多平台（sub2api / new-api）多认证模式（账号密码 / Access+Refresh Token / 系统令牌+用户 ID）；按平台 / 状态 / 余额类型三维筛选，按今日消费·余额·名称排序（默认今日消费降序，**「不监控」站点恒排最后**）；采集健康点（绿/黄/红）与登录冷却提示；站点级忽略余额告警开关；手动录入余额；余额历史曲线；可用分组按平台（Anthropic / OpenAI / Gemini …）分节展示；💰 上游成本明细（per-key 实扣 / 上游成本 / 折扣节省，手动同步与回补）；**自营站标记**与运营成本记账（买号 / 订阅 / 服务器）                                                       |
| **收益统计**   | 按供应商 / 按分组两个维度聚合收益·实扣成本·利润·请求数，均可展开子账号明细（未匹配上游 key 的账号显式标记）；Top 15 三系列并排柱状图；支持日期范围（今日 / 昨日 / 7 天 / 30 天 / 自定义）                                                                                                                                                                                                                                                                                                                                          |
| **分组倍率**   | 变更驱动快照追踪上游站点与本站的分组倍率：当前倍率 / 上次倍率 / 涨跌幅（持续展示到下一次变化）/ 生效时长；每实体变更历史时间线                                                                                                                                                                                                                                                                                                                                                                                |
| **上游成本同步** | 随供应商统一 sync 拉取各供应商 per-key `actual_cost` 落 monitor 库，首次回补 90 天历史；成本只增不减（上游清日志不会冲掉已采数据），跨零点 / 停机的缺口按 `finalized_through` 用逐日接口自动补齐；成本账本默认永久保留；只存 key 的 sha256 指纹 |
| **收入日结**   | sub2api `usage_logs` 只保留约一个月：每天 01:10（站点时区）把前一天按「日 × 用户 × 分组 × 账号」结算进 `usage_daily`（永久保留，只增不减）；统计读路径以结算进度为界，历史读汇总、未结算的日子（通常只有今天）实时查日志，结算漏跑会自动续结 |
| **稳定性**    | 被动流量色块矩阵：顶栏 KPI、按供应商/分组的可用性趋势、悬停看桶内明细、点击看账号弹窗、顶部排序（成功率 / 请求数 / 首字 / 吞吐 / 缓存）。窗口 5 分钟 / 30 分钟 / 1 小时 / 6 小时 / 24 小时，默认 1 小时。探测接口仍保留，本页不再入口。**详见** **[稳定性可视化](docs/DESIGN_NOTES.md#稳定性可视化)**                                                                                                                                                  |
| **模型检测**   | 对上游 Claude 渠道做指纹检测，可从本站 anthropic 账号勾选（含停用与错误账号，显示 sub2api 当前状态，正常的排最前；密钥不出后端）或手填地址与 Key，一次最多 10 个目标。检测项分四组：连通与网关指纹（消息 id 形态、注入量、限流头、**是否 0 注入**——按官方输入基线对账 + 20 次并发采样看号池，只检测不计分）、协议严格性（非法参数是否被拒、max\_tokens 硬上限、tool\_use id 前缀、thinking 签名原样回传与篡改拒绝、**官方签名交叉验证**（内置已知真签名交给目标续写，伪造后端会拒绝）、**分词器指纹**）、身份与人设（Claude Code 人设、系统提示泄露、型号与知识截止）、能力与采样（图片 / PDF / 严格 Schema / 采样熵，默认关闭）。跑完后另有一道**零请求的跨请求审计**：缓存门槛、usage 守恒、thinking 自洽、消息 id 字母表与重复（网关重组 / 回放）、thinking 签名来源（号池账号数、账号 UUID 是否编造、签名里的型号是否与请求一致、签名长度与思考量是否相容——贴签名 / 伪造签名体系）、平台形态交叉一致 —— 这些矛盾只在跨请求比对时才暴露。结论以**真实性评分**为主，并给出**得分证据链**：每个计分项拿了几分、满分多少、没拿到分的原因、扣分与封顶各是哪一项；渠道分类（号池 / 包装 / Bedrock 等）折叠在下方，只作参考、不计入真实性。逐项可下钻到脱敏请求与原始响应，结果落库可对照历史，历史报告按当时的规则原样展开证据链。降智对照（鹈鹕作品 + 糖果题）在[鹈鹕测试](docs/PELICAN.md)页做。**详见** **[模型检测（渠道指纹）](docs/DESIGN_NOTES.md#模型检测渠道指纹)** |
| **授信台账**   | 客户授信额度与垫付应收账的**人工台账**：建档时从 sub2api 用户列表直接选人（已建档的禁选）；垫付 / 回款只追加分录，记错走冲正；敞口 = Σ垫付 − Σ回款，每次写入在同一事务内全量重算；80% / 100% 分级告警（边沿触发，闩锁落库）。KYC 实名资料加密落库，支持管理端代录与客户自助填报 + 审核流。**详见** **[授信台账](docs/DESIGN_NOTES.md#授信台账人工记账)**                                                                                                                                                                                                                                 |
| **系统设置**   | 数据刷新频率（per-provider 错峰调度，热更新免重启）；余额预警（充值倍率折 CNY，跌破发一次、仍偏低按间隔提醒（默认 24h），状态落库重启不重发；可按站点单独静音或指定渠道，新上游默认飞书）；倍率变更预警；钉钉 / 飞书 / Telegram / 邮件（SMTP）通知渠道（卡片消息：飞书交互卡片、Telegram 内联按钮、钉钉 ActionCard、HTML 邮件；支持加签与测试发送）                                                                                                                                                                                                                                                                                                                                       |

</details>

> **📐 每个数字背后的口径、取舍与实现约束，见** **[docs/DESIGN\_NOTES.md](docs/DESIGN_NOTES.md)** —— 成本为什么取上游实扣而非本站推算、分组利润合计为什么偏高、稳定性色点为什么取最差而非平均，都在那里。

## 技术栈

| 组件   | 技术                                                    |
| ---- | ----------------------------------------------------- |
| 后端   | Go 1.25, gin, viper, robfig/cron, pgx/v5              |
| 前端   | Vue 3.4+, Vite 5, Pinia, Tailwind, chart.js, vue-i18n |
| 自身存储 | PostgreSQL（pgx/v5，内嵌 migration，启动时自动建表）               |
| 数据源  | sub2api 线上 PostgreSQL（**只读**）                         |

***

## 部署方式

### 方式一：Docker（推荐用于线上）

镜像已内嵌前端与时区库，单容器即可运行 —— 本项目连接两个 Postgres 库：sub2api 库（**只读**，取上游数据）与 monitor 库（**可写**，存自身数据）。二者都是外部库，可以是同一个 PG 实例上的不同 database，镜像本身不含数据库、容器无状态。

```bash
docker pull winsdon8/midstream-ops:latest
```

部署文件在 `deploy/`：

```bash
cd deploy
cp .env.example .env      # 按注释填写，至少 3 个密钥 + 两套 DB 账号
docker compose up -d
curl http://127.0.0.1:9090/health
```

**三个部署前必须注意的点**（详见 [deploy/DOCKER.md](deploy/DOCKER.md)）：

1. **网络名要先查再填**。容器靠接入 sub2api 已有的 docker 网络来访问它的 Postgres，而 compose 会给网络名加项目名前缀。先跑 `docker network ls | grep sub2api` 拿到真实名字填进 `.env` 的 `SUB2API_NETWORK`。
2. **`MONITOR_CREDENTIALS_KEY`** **首次部署就要配**，否则供应商密码与 KYC 的 PII 明文落库；且换密钥会让旧密文永久无法解密。
3. **首次部署需先建 monitor 库并授权**（表结构由程序自动迁移）。注意 PostgreSQL 15+ 必须显式 `GRANT ALL ON SCHEMA public`，否则首次建表报 permission denied。**无需** `monitor_data` 数据卷。

配置全部走 `MONITOR_` 前缀的环境变量，命名规则是配置键的 `.` 换 `_` 再大写（`sub2api_db.host` → `MONITOR_SUB2API_DB_HOST`），无需挂载 `config.yaml`。

端口默认只绑 `127.0.0.1`。本站含成本、利润、客户授信与 KYC 数据，对外访问请在宿主机用 Nginx / Caddy 反代并配置 TLS 与访问控制，**不要直接裸露公网**。

#### 自行构建镜像

```bash
docker build -t midstream-ops:dev .
```

或用封装脚本（自动识别本机的 docker / podman）：

```powershell
.\deploy\build.ps1                                    # 本地 dev 镜像
.\deploy\build.ps1 -Version 0.1.0 -User <用户名> -Push  # 构建并推送
```

***

### 方式二：源码编译（单二进制）

需要 Go 1.25+、Node 20+、pnpm 10+。日常开发请直接看下方「[本地开发](#本地开发免编译不产出-exe)」，无需编译。

**1. 配置**

```bash
cp backend/config.example.yaml backend/config.yaml
```

编辑 `backend/config.yaml`：

| 配置项                               | 说明                                                                     |
| --------------------------------- | ---------------------------------------------------------------------- |
| `auth.username` / `auth.password` | 监控端登录账密                                                                |
| `auth.jwt_secret`                 | **必填**，≥32 字节随机串                                                       |
| `sub2api_db.*`                    | 线上 sub2api Postgres（只读账号即可，DSN 会强制 `default_transaction_read_only=on`） |
| `store_db.*`                      | 本项目自己的 monitor Postgres（**可写**，表结构启动时自动迁移）                             |
| `cost.interval_minutes`           | 上游成本同步间隔，默认 10 分钟                                                      |
| `cost.retention_days`             | 成本明细保留天数，默认 0 = 永久保留（上游日志会被清，删了就补不回）                    |
| `timezone`                        | 与 sub2api 主站一致（影响「今日」口径）                                               |

> 供应商站点的登录邮箱与密码不在配置文件里，而是在「上游管理」页面录入后加密存进 monitor 库（接口只回显 `has_password` 布尔）。

> ⚠️ `config.yaml` 含真实凭据，已在 `.gitignore` 中，**勿提交**。

**2. 编译**

```bash
cd frontend && pnpm build && cd ../backend && go build -tags embed -o server.exe ./cmd/server
```

产物：`backend/server.exe`（内嵌前端）。等价的 make 封装为 `make build-embed`（需已安装 GNU make）。

> **注意：** `-tags embed` 会把前端嵌入二进制。不带此参数编译的程序不含前端界面。

**3. 运行**

```bash
cd backend && ./server.exe
```

访问 `http://localhost:9090`，用 `config.yaml` 中的账密登录。

***

## 本地开发（免编译，不产出 exe）

两种方式，按场景选：

| <br />    | 方式 A：双终端   | 方式 B：单进程                |
| --------- | ---------- | ----------------------- |
| **适用**    | 日常开发、调前端   | 验证 embed 部署形态           |
| **前端热更新** | ✅ HMR 毫秒生效 | ❌ 须重新 `pnpm build` + 重启 |
| **访问**    | `:3001`    | `:9090`                 |
| **进程**    | 2 个终端      | 1 条命令                   |

首次需安装依赖：`cd backend && go mod tidy` + `cd frontend && pnpm install`。

### 方式 A：双终端（推荐，日常用这个）

终端 1 — 后端（`go run` 直接跑源码，无 embed）：

```bash
cd backend && go run ./cmd/server
```

终端 2 — 前端（vite dev server，代理 `/api` → :9090）：

```bash
cd frontend && pnpm dev
```

访问 `http://localhost:3001`。改前端 HMR 自动生效；改后端 `Ctrl+C` 后重跑 `go run`（构建缓存命中约 2-5 秒）。

### 方式 B：单进程（后端托管前端，一条命令）

```bash
cd frontend && pnpm build && cd ../backend && go run -tags embed ./cmd/server
```

访问 `http://localhost:9090`。同样不产出 `server.exe`。

- ⚠️ **没有前端热更新**：每改一个 Vue 文件都要重跑整条命令（`pnpm build` 实测约 4 秒 + 后端重启约 5 秒）。调前端请用方式 A。
- `dist/` 已被 `backend/.gitignore` 忽略，**首次必须先** **`pnpm build`**，否则 `//go:embed all:dist` 会因目录不存在而编译失败。
- 价值在于能覆盖方式 A 测不到的部署态问题：CSP、SPA 路由回退、静态资源路径。

### 排障

> 端口可通过 `frontend/.env` 的 `VITE_DEV_PORT` / `VITE_DEV_PROXY_TARGET` 覆盖。
>
> 若后端报 `bind: Only one usage of each socket address`，说明 :9090 已被占用——通常是之前构建的 `backend/server.exe` 仍在后台常驻。查杀：
>
> ```powershell
> Get-NetTCPConnection -LocalPort 9090 -State Listen | Select-Object OwningProcess
> Stop-Process -Id <PID>
> ```

> Makefile 里的 `dev-backend` / `dev-frontend` / `tidy` 是上述命令的等价封装，**需本机已安装 GNU make**（Windows 默认没有）。没装 make 就直接用裸命令。

### 测试

```bash
# 后端（用 -race 而非 -cover：本机 Go 工具链缺 covdata 时 -cover 会假报错）
cd backend && go vet ./... && go test -race ./...

# 前端纯函数单测（vitest，复用 vite.config.ts 的 @ alias）
cd frontend && pnpm test && pnpm typecheck
```

前端只测纯函数（`src/utils/*.spec.ts`）—— 排序与筛选、延迟分档、行级评级、关联搜索这类有边界条件的逻辑都刻意抽成了不依赖 Vue 的纯函数，组件层留给端到端手测。

***

## 项目结构

```
midstream-ops/
├── backend/                Go 1.25 + gin + viper + robfig/cron + pgx/v5
│   ├── cmd/server/         入口（装配 + 优雅退出）
│   └── internal/
│       ├── config/         配置加载校验（上游 PG DSN 强制只读）
│       ├── handler/        HTTP 处理器
│       ├── service/        业务逻辑（余额采集 / 探测 / 倍率 / 统计 / 调度 / 授信台账 / 渠道检测）
│       ├── repository/     sub2api 库只读查询 + monitor 库读写（内嵌 migration）
│       ├── pkg/            response envelope / jwt / secretbox（凭据与 PII 加密）
│       ├── server/         路由 + 中间件（管理员 JWT / 嵌入会话 / CSP frame-ancestors）
│       └── web/            前端 embed（-tags embed）
│
├── frontend/               Vue3 + Vite5 + Pinia + vue-router4 + Tailwind + chart.js + vue-i18n
│
├── deploy/                 部署文件
│   ├── docker-compose.yml  容器编排（无数据卷，连外部 PG）
│   ├── .env.example        环境变量模板（含 STORE_DB / SUB2API_DB）
│   ├── build.ps1           镜像构建脚本
│   ├── DOCKER.md           Docker 部署说明
│   ├── UPGRADE_TO_PG.md    从 SQLite 版升级指南
│   └── migrate-sqlite/     SQLite → PG 一次性数据迁移脚本
│
└── docs/
    ├── DESIGN_NOTES.md     口径与设计说明
    └── RELAY_PURITY_DETECTION.md  中转纯度检测方法（0 注入 / 签名真伪）
```

## 界面预览

| 菜单   | 预览                                 |
| ---- | ---------------------------------- |
| 仪表盘  | ![仪表盘](docs/images/dashboard.png)  |
| 上游管理 | ![上游管理](docs/images/providers.png) |
| 收益统计 | ![收益统计](docs/images/stats.png)     |
| 系统设置 | ![系统设置](docs/images/settings.png)  |

## API 概览

所有管理端接口需 `Authorization: Bearer <token>`（`POST /api/v1/auth/login` 获取）。统一 envelope `{code, message, data}`，分页为 `PaginatedData{items,total,page,page_size,pages}`。`/api/v1/embed/*` 是例外，走独立的嵌入会话体系（见文末）。

<details>
<summary><b>展开完整接口列表</b></summary>

| 方法              | 路径                                                        | 说明                                             |
| --------------- | --------------------------------------------------------- | ---------------------------------------------- |
| POST            | `/api/v1/auth/login`                                      | 登录                                             |
| GET             | `/api/v1/auth/me`                                         | 当前用户                                           |
| GET             | `/api/v1/dashboard/summary`                               | 区间汇总（收益 / 成本 / 利润 / 请求数 / 新增用户 / 活跃用户）         |
| GET             | `/api/v1/dashboard/trend?days=`                           | 趋势                                             |
| GET/POST        | `/api/v1/providers`                                       | 供应商列表 / 新建                                     |
| PUT/DELETE      | `/api/v1/providers/:id`                                   | 更新 / 删除                                        |
| POST            | `/api/v1/providers/test-connection`                       | 测试站点登录                                         |
| GET             | `/api/v1/providers/scan`                                  | 按账号名【】前缀给出建站建议（含该前缀下的账号 id）                    |
| GET             | `/api/v1/providers/scan-urls`                             | 按账号 base\_url 归组（不依赖命名习惯）                      |
| POST            | `/api/v1/providers/import`                                | 批量建站并顺带写入账号关联                                  |
| GET/PUT         | `/api/v1/providers/:id/links`                             | 该站关联的账号 / 全量替换关联集合                             |
| GET             | `/api/v1/providers/:id/accounts`                          | 子账号聚合                                          |
| POST            | `/api/v1/providers/:id/balance/refresh`                   | 刷新余额                                           |
| PUT             | `/api/v1/providers/:id/balance`                           | 手动录入余额                                         |
| GET             | `/api/v1/providers/:id/balance/history`                   | 余额历史                                           |
| GET             | `/api/v1/providers/:id/costs?start=&end=`                 | 上游 per-key 成本明细（实扣 / 上游成本 / 匹配状态）              |
| POST            | `/api/v1/providers/:id/costs/sync`                        | 手动同步上游成本（`?backfill=true` 回补 90 天历史）           |
| GET             | `/api/v1/providers/:id/operating-costs?start=&end=`       | 自营站运营成本明细与合计（区间缺省为本月至今）                        |
| POST            | `/api/v1/providers/:id/operating-costs`                   | 记一笔运营成本（**仅自营站**，否则 400）                       |
| DELETE          | `/api/v1/operating-costs/:id`                             | 删除一笔运营成本                                       |
| GET             | `/api/v1/providers/:id/reconcile`                         | 充值对账：汇总 + 充值列表（含到账核对与对账汇总）                     |
| POST / PUT / DELETE | `/api/v1/providers/:id/recharges[/:rid]`              | 登记 / 修改 / 删除上游充值（改应到额度或时间会清空到账结果与对账记录、下一轮重算；只改付款额 / 备注则保留） |
| GET             | `/api/v1/providers/:id/recharges/:rid/checks`             | 一笔充值最近 50 条对账记录                                   |
| POST            | `/api/v1/providers/:id/recharge-checks/:cid/ack`          | 确认一次不明扣减（可附备注）                                   |
| GET             | `/api/v1/stats/providers?start=&end=`                     | 按供应商统计（含子账号明细、成本完整性标记）                         |
| GET             | `/api/v1/stats/groups?start=&end=`                        | 按分组统计（结构与供应商维度同构；成本为按用量占比分摊值）                  |
| GET             | `/api/v1/rates/history?scope=&provider_id=&changes_only=` | 倍率变化历史（变更驱动快照，LAG 推导涨跌）                        |
| GET             | `/api/v1/rates/current?scope=local\|upstream`             | 当前生效倍率列表（含上次倍率与生效时长）                           |
| GET/PUT         | `/api/v1/self`                                            | 本站连接（自动建号用的 admin 凭据，保存即验证；设置页配置）            |
| GET             | `/api/v1/self/local-groups`                               | 本站分组下拉选项                                       |
| GET             | `/api/v1/stability/passive?minutes=&exclude_status=`      | 被动稳定性（含 SLA / `error_count` / `groups` / 归属）。`exclude_status` 默认 `400,403,429,529` 不计失败，传空串关闭 |
| GET             | `/api/v1/stability/probes`                                | 探测记录（分页）                                       |
| GET             | `/api/v1/stability/probes/summary?minutes=`               | 探测汇总（含归属与 `groups`；`last_success` 限窗口内）        |
| GET             | `/api/v1/stability/probes/trend?account_id=&minutes=`     | 单账号探测趋势                                        |
| POST            | `/api/v1/stability/probe/run`                             | 手动探测（`{account_id}` 同步 / `{provider_id}` 异步）   |
| GET             | `/api/v1/stability/health`                                | 账号健康状态（六状态 + 当日探测预算）                           |
| GET             | `/api/v1/stability/health/events?account_id=`             | 状态迁移时间线                                        |
| PUT             | `/api/v1/stability/health/:id/disabled`                   | 人工启停账号探测                                       |
| GET/PUT         | `/api/v1/settings/strategy`                               | 自动化与策略（刷新频率 / 预警开关，热更新）                        |
| GET/PUT         | `/api/v1/settings/notify`                                 | 通知渠道（钉钉 / 飞书 / Telegram / 邮件，凭据脱敏回显）         |
| POST            | `/api/v1/settings/notify/test`                            | 渠道测试发送                                         |
| GET/PUT         | `/api/v1/settings/status-push`                            | 渠道状态图定时推送（含推送分组勾选集、底部文案与上次推送结果）              |
| GET             | `/api/v1/settings/status-push/preview`                    | 按当前设置渲染一张状态图（直接返回 `image/png`，不发送）             |
| POST            | `/api/v1/settings/status-push/test`                       | 立即推送一次，逐群返回成功或 Telegram 报错原因                    |
| GET             | `/api/v1/credit/summary`                                  | 授信总览（客户数 / 授信总额 / 敞口合计 / 超额与预警客户数）             |
| POST            | `/api/v1/credit/recalc`                                   | 全量重算敞口与告警闩锁（幂等兜底）                              |
| GET             | `/api/v1/credit/sub2api-users`                            | 建档下拉数据源（读线上 users 表，标记已建档；PG 不可用时 503，前端降级为手填） |
| GET/POST        | `/api/v1/credit/customers`                                | 客户列表（支持 `sort`/`order`，白名单列） / 新建（重复建档返回 409）  |
| GET/PUT/DELETE  | `/api/v1/credit/customers/:id`                            | 详情 / 更新 / 归档（软删，台账保留）                          |
| POST            | `/api/v1/credit/customers/:id/recalc`                     | 单客户重算                                          |
| GET/POST        | `/api/v1/credit/customers/:id/ledger`                     | 台账分录列表 / 记一笔（垫付或回款）                            |
| POST            | `/api/v1/credit/ledger/:id/reverse`                       | 冲正（写等额反向分录，原分录保留）                              |
| GET/PUT         | `/api/v1/credit/customers/:id/kyc`                        | KYC 资料读取 / 保存（PII 加密落库）                        |
| POST            | `/api/v1/credit/customers/:id/kyc/review`                 | 审核（通过 / 驳回，驳回须填意见）                             |

嵌入页接口（sub2api iframe，**独立于管理员 JWT**，身份来自 sub2api 透传 token 换取的短期会话）：

| 方法      | 路径                                      | 说明                                                 |
| ------- | --------------------------------------- | -------------------------------------------------- |
| POST    | `/api/v1/embed/plaza/session`           | 换会话（免鉴权）                                           |
| GET     | `/api/v1/embed/plaza/models`            | 模型广场数据                                             |
| POST    | `/api/v1/embed/kyc/session`             | 换会话（免鉴权）                                           |
| GET/PUT | `/api/v1/embed/kyc/profile`             | 客户自助读取 / 提交 KYC（身份取自会话，请求体无 `user_id`）             |
| POST    | `/api/v1/embed/media/session`           | 换会话（免鉴权）                                           |
| GET     | `/api/v1/embed/media/keys`              | 用户可用 Key（**掩码**）及每把 Key 的生成模型                      |
| POST    | `/api/v1/embed/media/generate`          | 文生图 / 文生视频 / 图生视频（JSON，须带 `client_request_id` 幂等键） |
| POST    | `/api/v1/embed/media/edits`             | 图生图（multipart，参考图流式转发上游）                           |
| GET     | `/api/v1/embed/media/tasks`             | 任务列表，顺带刷新在途视频任务状态                                  |
| GET     | `/api/v1/embed/media/tasks/:id/content` | 产物代理（归属校验在 SQL 里，越权返回 404）                         |

</details>

## 上游充值对账

防两件事：充值后上游**少加**余额，以及上游在使用记录之外**偷偷扣**余额。

**只对登记过的充值对账**。入口在上游管理的「对账」按钮（仅自动采集余额的站点）。没登记过充值的站点不对账、不推送。

**怎么对**（以「余额 100，充值 10000，实际到账 10010」为例）：

1. **到账核对**：在充值时间前 2 小时到后 48 小时内，找余额加期间消耗的上涨台阶。
   - 台阶前的余额是「充值前余额」（100），台阶本身是「实到」（10010），台阶后的余额是「起算余额」（10110）。
   - 判定结果：足额 / 多到账（只提示）/ 到账不足 / 待到账 / 未到账（48 小时内没找到台阶）/ 无法核对（早于监控开始采集）。
2. **按间隔对账**（默认每 3 小时）：
   - 理论余额 = 起算余额 − 之后的上游消耗，拿来和实际余额比，算出差额。
   - 只看差额的「本期变化」：
     - 少于 −容差，记为不明扣减；
     - 多于 +容差，记为未登记入账，只提示，不推送。
   - 只看变化量的好处：一次没登记的充值把差额整体抬高之后，后面的扣减照样能发现。
   - 每个对账点取它之后 30 分钟内的读数，取中位数，用来吸收读数抖动。
3. **接续**：登记了新的充值后，从新充值到账后的余额重新起算，旧充值的对账在新充值到账前停止。
   - 同一个到账台阶只能被一笔充值认领。
   - 前一笔充值的到账识别截止到后一笔充值时间窗的起点，避免前一笔没到账时把后一笔的到账抢走。
   - 补登或改时间之后识别出新台阶，更早那笔充值越过该台阶的对账记录会作废。
4. **补登与修改**：
   - 到账识别不限于充值后 48 小时，只要快照还在保留期内（默认 90 天），补登旧充值、或者修改了应到额度 / 充值时间的旧充值，都能重新识别。
   - 只改付款额或备注时，到账结果和对账记录都保留。

**消耗为什么要自己算**：上游的 `total_actual_cost` 是留存日志的合计，不是终身累计，上游清理旧日志时它会回退。线上实测：闲置账号每 6 小时降一截；walk 在 11-20 两小时内回退了 12 万。所以相邻两次读数之间的消耗按下面的规则算：

- 优先用 Δtotal（实测更准，3 小时残差标准差约 1.5）；
- Δtotal 回退，或比 Δtoday 少 6 以上时，判定为上游在清日志，改用 Δtoday；
- 上游跨日时，today 归零，此时用 Δtotal，前提是两者对得上；
- 对不上就标为「数据中断」，从下一个点重新起算。

**推送**：不明扣减和到账不足 / 未到账，每天 09:00（站点时区）每个站点汇总推一条。同一条异常只推一次。渠道用余额预警的渠道，站点自己选了渠道的以站点为准。

**配置**：系统设置 →「上游充值对账」。

| 设置项 | 默认值 | 说明 |
|---|---|---|
| 开关 | 开 | 关闭后不再识别到账、不对账、不推送 |
| 容差 | ¥5 | 按站点充值倍率折成上游额度 |
| 对账间隔 | 3 小时 | 可设 1～24 小时，修改只影响之后新产生的对账点 |

**口径限制**：
- 没登记的充值无法核对。
- 如果上游把多扣的钱藏进使用记录（虚高 actual_cost），理论余额会跟着一起变，这种情况看不出来，仍靠成本明细里的官价对照发现。
- 一笔充值如果分两次到账，只能识别第一次；第二次会显示为未登记入账。

## 嵌入 sub2api（模型广场 / KYC 自助 / 生图生视频）

三个页面通过 sub2api 的「自定义菜单页面」以 iframe 嵌入，用户身份来自 sub2api 透传的 token。

**配置三项必须同时齐备**，缺一页面就打不开。环境变量部署（Docker）：

```bash
MONITOR_PLAZA_ENABLED=true
MONITOR_PLAZA_SUB2API_BASE_URL=https://your-sub2api.com   # 用作 CSP frame-ancestors，只允许该站点嵌入
MONITOR_PLAZA_SUB2API_JWT_SECRET=<与 sub2api 的 jwt.secret 完全一致>
```

等价的配置文件写法：

```yaml
plaza:
  enabled: true
  sub2api_base_url: "https://your-sub2api.com"
  sub2api_jwt_secret: "<与 sub2api 的 jwt.secret 完全一致>"
```

`enabled=true` 而后两项为空时进程会启动失败并报明确原因，不会带着半截配置跑起来。

sub2api 后台的自定义菜单 URL 填**嵌入页路径**而非站点根路径：

```
https://your-monitor.com/embed/plaza
https://your-monitor.com/embed/kyc
https://your-monitor.com/embed/media
```

sub2api 侧的 CSP `frame-src` 会自动放行该 origin（读自定义菜单配置动态注入），保存设置即生效，无需重启对方。

### 生图 / 生视频（额外配置）

该页让用户用**自己的 API Key** 调 sub2api 网关生成图片与视频。它在上面三项之外还需要：

```bash
MONITOR_MEDIA_ENABLED=true
MONITOR_MEDIA_GATEWAY_BASE_URL=https://api.your-sub2api.com   # 网关 API 基址
MONITOR_MEDIA_MAX_PENDING_VIDEOS=3                            # 单用户在途视频任务上限
MONITOR_MEDIA_TASK_RETENTION_DAYS=30                          # 任务记录保留天数
```

`gateway_base_url` **刻意独立于** **`plaza.sub2api_base_url`**：后者被归一化成纯 origin 专供 CSP `frame-ancestors` 使用，语义是「谁能嵌入本站」；前者是「本站去调谁的 API」。线上二者可能同域，但网关独立部署时会分叉。

开关独立于 `plaza.enabled`：生图会真实花用户的钱，可以在开着广场的同时关掉它（`plaza.enabled` 仍是嵌入身份体系的总开关，必须为 true）。

#### 产物转存（Cloudflare R2）

**不配这一项，用户刷新页面就看不到自己付费生成的图了。** 图片通常走 b64 随提交响应返回一次（上游偶尔只回一个产物直链，后端会回源下载后照常转存），视频只有一个带认证的临时端点且上游保留期约半天。转存后前端拿到的是不需要认证、不会过期的普通 URL。

建桶（Cloudflare 控制台）：

1. **R2 → Create bucket**，名字如 `media-artifacts`
2. bucket → **Settings → Public access → 绑定自定义域**（如 `media.your-domain.com`）
   **必须用自定义域**：R2 自带的 `*.r2.dev` 有严格速率限制，生产会被限流
3. **R2 → Manage API Tokens → Create Token**，权限选 **Object Read & Write**，作用域限定到这一个 bucket
4. Account ID 在 R2 首页右侧

```bash
MONITOR_MEDIA_R2_ENABLED=true
MONITOR_MEDIA_R2_ACCOUNT_ID=xxxxxxxxxxxxxxxx
MONITOR_MEDIA_R2_BUCKET=media-artifacts
MONITOR_MEDIA_R2_ACCESS_KEY_ID=xxxxxxxx
MONITOR_MEDIA_R2_SECRET_ACCESS_KEY=xxxxxxxx
MONITOR_MEDIA_R2_PUBLIC_BASE_URL=https://media.your-domain.com
```

图片同步转存（几百 KB，相对 5-10 秒的生成耗时可忽略；上游只回直链时回源下载，单张上传失败重试一次），视频后台异步转存（几十 MB，放在列表查询里会把请求拖成几十秒）。转存失败不影响生成本身：任务照常成功，前端回落到 inline / 代理路径，只是刷新后不可见。

R2 上的对象不随任务删除同步清理——建议在桶上配一条生命周期规则（如 90 天后删除），避免让「删记录」这个高频操作依赖一次跨境网络调用。

**⚠️ 这个功能会花用户的真钱，上线前务必了解三条规则：**

1. **视频费用在提交成功那一刻即扣除，即便生成结果被上游内容审核拒绝也不退还。** 页面因此对视频任务强制二次确认，并在提交前展示预估金额。
2. **图片计费按最长边判定档位**（≤1024 为 1K，≤2048 为 2K，更大为 4K）。`2560x1440` 会按 4K 计费而不是 2K —— 表单实时显示档位徽章。
3. **预估费用 = 单价 × 数量 × 倍率**，且单价可被分组的 `image_price_*` / `video_price_*` 覆盖。本站从只读 PG 读取这些列并按 sub2api 的口径折算，页面显示的是**已含倍率的最终价**。倍率或分组定价改动后，预估会在下次打开页面时自动跟上。

两个尺寸参数**互斥**，取决于模型：Grok 图片模型用 `aspect_ratio`（14 档）+ `resolution`（1k/2k），传 `size` 会被 sub2api 网关删掉；`gpt-image-*` 用 `size`（真实 `宽x高`），不认 `aspect_ratio`。前端按后端下发的 `size_mode` 自动切换控件，新模型上线需在 `service/media_catalog.go` 手工登记。

`size` 必须满足上游硬约束：宽高均为 16 的倍数、最长边 ≤3840、总像素 655360~8294400。前端只提供合法预设（`utils/mediaModel.ts` 的 `IMAGE_SIZE_BY_RATIO`），后端 `checkImageSizeBounds` 再拦一道。注意 **16:9 / 2:1 这类宽比例没有 1K 档**——1K 要求最长边 ≤1024，此时像素上限不足下限，数学上不存在合法取值。

`gpt-image-*` 另外支持 `quality`（`low` / `medium` / `high` / `auto`，**2.5 及更高版本**再加 `xhigh` / `max`）与 `output_format`（`png` / `jpeg` / `webp`）。版本判定按模型名解析而非硬编码清单，`gpt-image-2.6` 及后续版本自动继承高阶档位。选 `jpeg` / `webp` 时才露出 `output_compression`（0-100），`png` 是无损编码，带上游会 400。

部分模型会被上游静默替换（`grok-imagine` → `grok-imagine-image-quality`；无参考图的 `grok-imagine-video-1.5` → `grok-imagine-video`）。本站在登记表里记下这层关系，**按替换后的模型报价**并在 UI 上明确提示，避免用户以为自己在用另一个模型。

明文 key 的流向：后端从只读 PG 按会话用户查出该用户的 key，仅用于「后端 ↔ 网关」这一段请求，**不下发浏览器、不进任务表、不进日志**。前端只见掩码（`sk-...ab12`）。R2 凭据同理，建议只走环境变量注入。

### 排查 `Refused to frame ... frame-ancestors 'none'`

浏览器控制台报这个错时，按顺序核对：

1. **`MONITOR_PLAZA_SUB2API_BASE_URL`** **是否填了。** 为空时中间件下发 `frame-ancestors 'none'`（fail-closed），任何站点都嵌不了。这是最常见的原因。
2. **值是否为 origin 形式。** 必须 `https://host`，不带路径、不带尾斜杠，且与浏览器地址栏的 sub2api 域名完全一致。
3. **`MONITOR_PLAZA_ENABLED`** **是否为 true。** 嵌入页全关时不再挂载该中间件，`/embed/*` 不会下发任何 CSP —— 若此时仍报错，说明跑的是旧版本二进制。

验证命令（**必须用** **`-X GET`**）：

```bash
curl -s -D - -o /dev/null -X GET https://your-monitor.com/embed/plaza | grep -i content-security-policy
```

期望输出 `frame-ancestors https://your-sub2api.com`。

> `curl -I` 发的是 HEAD 请求，中间件只处理 GET，用 HEAD 探测**永远看不到这个头**，会误判成「头没下发」。

## Telegram 渠道状态推送

运营定时把各公开分组的状态推到 Telegram 客户群：一张「渠道状态」卡片图，每个分组一张卡（名称 + 倍率、右上角状态、8 个色块、成功率、缓存率）。色块与状态默认全部用**真实流量**算，不做主动探测；需要演示或联调时可以打开「模拟数据」开关（见下表）。

配置入口：**设置 → 渠道推送**。填好 chat_id 后先点「预览」核对样式，再点「立即推送测试」确认群里收到，最后打开启用开关。

### Telegram 设置指引

1. Telegram 里找 **@BotFather** → `/newbot`，按提示设好名称和用户名，拿到 Bot Token（形如 `123456:ABC...`）。把 Token 填进本站「设置 → 通知渠道 → Telegram → Bot Token」。**只用来推状态图的话，「启用」可以不勾** —— 状态图推送读的是已保存的 Bot Token，与「启用」开关无关。
2. 把机器人拉进目标群。群开了「禁止发送媒体」的话，要给机器人发图权限，或者设成管理员。**频道必须把机器人设为管理员。**
3. 获取 chat_id：在群里发一条 `/start@你的bot用户名`，然后浏览器打开 `https://api.telegram.org/bot<Token>/getUpdates`，在 `message.chat.id` 里找。
   - 超级群 id 形如 `-100xxxxxxxxxx`；公开频道可以直接填 `@频道用户名`。
   - 如果 getUpdates 是空的：BotFather 默认开着隐私模式，机器人只收命令。确认发的是带 @ 的命令；或者用 `/setprivacy` → Disable 后，把机器人移出再重新拉进群。
   - 群从普通群升级成超级群后 chat_id 会变。推送失败时页面会提示新 id，直接复制替换即可。
4. 网络：服务器要能访问 `api.telegram.org`。部署在大陆的机器要设置 `HTTPS_PROXY` 环境变量，Go 默认 Transport 会读它。

### 配置项

```yaml
# 可选：改用完整字体（默认用内嵌的 Noto Sans SC 子集，单二进制直接可用）
status_push:
  font_path: ""
```

其余配置（启用、间隔、窗口、目标群、推送分组、标题、底部文案）都在「设置 → 渠道推送」页面维护，存 monitor 库并**热更新**，改完不需要重启。

| 项 | 可选值 | 说明 |
| --- | --- | --- |
| 间隔 | 30 / 60 / 120 / 180 / 240 / 360 / 720 分钟 | 换算成对齐整点的 cron 表达式（如 30 → `*/30 * * * *`）；非法值夹到 60 |
| 窗口 | 60 / 90 / 180 / 360 分钟 | 默认 90 分钟，固定 8 块，每块 = 窗口 ÷ 8 |
| 目标群 | 任意个 `-?\d+` 或 `@channel` | 支持多个群/频道；格式在保存时就校验 |
| 推送分组 | 勾选（白名单） | 勾选了才推；新增分组默认不推。只列 `active` 且非专属的分组。图上按窗口内请求数降序排列（相同时按后台 `sort_order`） |
| 底部文案 | 两句（各 ≤120 字） | 所选分组窗口内全部正常（无「异常」、无低于 60 分的色块）时用「今日全程未中断…」，否则自动换成不含该承诺的文案。Telegram 消息正文带 🛡；图片字体不含 emoji，图上只显示文字 |
| 标题 | 任意文本（自动截断到 32 字） | 默认「渠道状态」，图上左上角大标题 |
| 模拟数据 | 开 / 关（默认关） | 打开后状态改用后端生成的模拟值：每个色块约 90% 正常、10% 延迟，不会出现异常、无流量或灰块；**分组、倍率、勾选范围仍是真实的**。关闭即恢复真实流量。对定时推送、「立即推送测试」和预览都生效 |

两个上限值得知道：**标题最长 32 字**（Telegram caption 硬限制所致，超长会让所有群一起发送失败），**单图卡片数有上限**（图片「宽+高 ≤ 10000」所致；上限由渲染层按布局反推，当前 62 张）。所选分组超过上限时，只画请求量最大的前 M 个，图上的独立一行与消息正文都会写明「共 N 个、仅显示前 M 个」。请少勾几个分组收窄范围，而不是放任图被 Telegram 拒收。

「预览」按**表单当前值**渲染（未保存的窗口/勾选/模拟数据开关改动也一样生效），「立即推送测试」则用**已保存**的设置 —— 前者用来核对改动，后者用来验证真实链路。

模拟数据有三点要知道：

- **图上没有任何「模拟」标记**，群里看到的和真实图一模一样。只有消息正文不同：去掉了「真实流量」和 SLA 排除口径两段（那两句描述的是真实数据的算法）。设置页的「最近一次推送」会标出那次用的是不是模拟数据，后端日志也带「mock 数据」字样。
- **底部文案恒为「全部正常」那一句**：模拟数据只有正常和延迟，单纯延迟不算中断。
- **同一时段反复出图结果一致**（种子取「分组 + 时间槽」），预览和紧接着的推送是同一张图，连续两次推送的历史色块对得上；图上的排序按模拟请求量，每个分组固定，不随真实流量变化。

## 安全说明

- 上游 sub2api PG 只读双保险：只读账号 + DSN 强制 `default_transaction_read_only=on`；自身数据写在独立的 monitor 库
- **写自己站点只走 admin API**（自动建号）：绝不写上游 DB；本站凭据保存时即登录并校验 admin 权限
- 上游 key 永不出后端：探测请求的 key 仅用于单次请求，接口 / 日志 / 错误信息全部脱敏
- 供应商登录密码、token 不在接口回显（仅 `has_password` 等布尔）；配置 `MONITOR_CREDENTIALS_KEY` 后 AES-256-GCM 加密写入 monitor 库
- 供应商站点前置 WAF 拦截非浏览器 UA：后端已内置浏览器 User-Agent 与连接重试；登录被拒自动进入阶梯冷却（30min → 2h → 6h），防止反复撞接口被拉黑 IP
- 通知渠道加签密钥 / Bot Token 脱敏回显（仅 `has_secret` 布尔），保存时留空表示不修改
- **授信模块永不写上游**：充值由人在 sub2api 后台手动执行，系统只记 monitor 库台账。sub2api 的会话绑定（JWT `bnd` = sha256(IP+UA)）会让服务端直连必然失败，并撤销该用户整个会话家族
- KYC 的 PII 加密写入 monitor 库，客户身份只取自会话上下文（请求体无 `user_id`）；嵌入端纯 Bearer 头鉴权、不用 Cookie；日志永不打 token 明文 / 证件号 / 联系方式

## 相关文档

| 文档                                                   | 内容                                         |
| ---------------------------------------------------- | ------------------------------------------ |
| [docs/DESIGN\_NOTES.md](docs/DESIGN_NOTES.md)        | 口径与设计说明 —— 收益成本利润口径、稳定性可视化取舍、渠道状态图口径、授信台账约束、渠道检测判据 |
| [docs/RELAY\_PURITY\_DETECTION.md](docs/RELAY_PURITY_DETECTION.md) | 中转纯度检测方法 —— 0 注入与签名真伪的探针、判据、实测报文与已知陷阱 |
| [deploy/DOCKER.md](deploy/DOCKER.md)                 | Docker 部署详解（网络、两套库账号、密钥、备份）                |
| [deploy/UPGRADE\_TO\_PG.md](deploy/UPGRADE_TO_PG.md) | 从 0.1.x SQLite 版升级到 PostgreSQL             |
| [PLAN.md](PLAN.md)                                   | 实施计划与架构决策记录                                |

***

## 许可证

本项目基于 [MIT 许可证](LICENSE) 授权。

Copyright (c) 2026 winsdon

***

<div align="center">

**如果觉得有用，请给个 Star 支持一下！**

</div>
