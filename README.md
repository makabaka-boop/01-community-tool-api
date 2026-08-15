# 社区共享工具借还管理服务

纯后端 RESTful API 服务，供物业人员和自助终端调用，管理社区共享工具的借出与归还。
- 语言：Go 1.22+（仅标准库 + 纯 Go SQLite 驱动 `modernc.org/sqlite`，无 CGO）
- 存储：SQLite（WAL 模式），文件持久化
- 监听：固定端口 **8101**
- 日志：`log/slog` 结构化 JSON 日志
- 软删除：用户/分类/工具均软删除，历史借用单永久保留
- 事务：借出、归还、库存变更全部在事务内完成，防库存负数与重复归还
- 信用积分（迭代三）：每位用户拥有信用账户与积分流水；归还按规则自动增减积分，借出校验最低准入分；积分变化与归还操作同事务提交并写入审计日志

## 目录结构

```
01-community-tool-api/
├── main.go                  # 入口：建表、装配路由、优雅关停
├── internal/
│   ├── models.go            # 领域模型、查询结构、时间工具
│   ├── database.go          # SQLite 打开/迁移/种子数据
│   ├── response.go          # 统一响应结构、错误码、JSON 读写
│   ├── middleware.go        # 结构化日志、Panic 恢复、请求 ID
│   ├── service.go           # 业务逻辑（事务、校验、统计、审计）
│   ├── handler.go           # HTTP 处理器
│   ├── router.go            # 路由装配（/api/v1 + /health）
│   ├── service_test.go      # 单元测试
│   └── credit_test.go       # 信用积分单元测试（含缺陷用例）
├── Dockerfile               # 多阶段、跨平台
├── .dockerignore
├── go.mod / go.sum
└── README.md
```

## 本地运行

```bash
go run .                          # 默认生成 ./community.db，监听 :8101
# 指定数据库路径：
DB_PATH=/tmp/community.db go run .
```

首次启动自动建表并写入 4 条分类示例（电动工具、手动工具、梯具、清洁工具）。

## 统一响应结构

```json
{ "code": 0, "message": "success", "data": { ... } }
```

错误时 `code` 非 0，`message` 为可读信息，HTTP 状态码与错误码对应：

| 错误码 | HTTP | 含义 |
| ------ | ---- | ---- |
| 1001 | 400 | 参数校验失败 |
| 1002 | 404 | 资源不存在 |
| 1003 | 422 | 用户已停用 |
| 1004 | 422 | 库存不足 |
| 1005 | 422 | 预计归还日期不能早于当天 |
| 1006 | 422 | 未归还借用单已达上限(5) |
| 1007 | 422 | 该借用单已归还（重复归还） |
| 1008 | 409 | 资源冲突（名称重复/存在未归还借用） |
| 1009 | 405 | 方法不允许 |
| 1010 | 422 | 信用积分不足，无法借用 |
| 5000 | 500 | 服务器内部错误 |

## 数据模型

- **users** 用户：id, name, phone, enabled, 软删除
- **categories** 分类：id, name(唯一), description, 软删除
- **tools** 工具：id, name, category_id, total, available, description, 软删除
- **borrow_orders** 借用单：id, user_id, tool_id, quantity, borrow_date, expected_return_date, actual_return_date, status(borrowed/returned), condition(good/damaged/lost), remark, overdue_days
- **operation_logs** 操作记录（审计）：id, operation_type, entity_type, entity_id, operator, detail, created_at
- **credit_accounts** 信用账户：user_id, score, created_at, updated_at（每位用户一条，初始积分 100）
- **credit_transactions** 积分流水：id, user_id, type, delta, balance_after, reason, ref_order_id, created_at

## 接口一览（前缀 `/api/v1`）

| 方法 | 路径 | 说明 |
| ---- | ---- | ---- |
| GET | `/health` | 健康检查 |
| GET/POST | `/categories` | 分类列表/新建 |
| GET/PUT/DELETE | `/categories/{id}` | 分类详情/修改/删除 |
| GET/POST | `/users` | 用户列表（支持 `status=enabled\|disabled`、`page`、`page_size`）/新建 |
| GET/PUT/DELETE | `/users/{id}` | 用户详情/修改/删除 |
| GET/POST | `/tools` | 工具列表（见下）/新建 |
| GET/PUT/DELETE | `/tools/{id}` | 工具详情/修改/删除 |
| GET/POST | `/borrows` | 借用单列表/借出 |
| GET | `/borrows/{id}` | 借用单详情 |
| POST | `/borrows/{id}/return` | 归还 |
| GET | `/stats/today-due` | 今日待还 |
| GET | `/stats/overdue` | 逾期清单 |
| GET | `/stats/popular-tools` | 热门工具排行（`limit` 默认 10） |
| GET | `/users/{id}/credit` | 用户信用详情（积分+等级） |
| GET | `/credit/transactions` | 积分流水分页（`user_id`、`type`、`page`、`page_size`） |
| POST | `/credit/adjust` | 人工调整积分（`user_id`、`delta`、`reason`） |
| GET | `/credit/ranking` | 信用排行（`limit` 默认 10，按积分降序） |
| GET | `/logs` | 操作记录（`page`、`page_size`） |

### 工具列表检索参数

`GET /api/v1/tools?name=电钻&category_id=1&available=true&sort_by=total&order=desc&page=1&page_size=10`

- `name`：名称模糊
- `category_id`：分类
- `available`：`true` 仅可借（available>0），`false` 仅已借完
- `sort_by`：`name`/`total`/`available`/`created_at`
- `order`：`asc`/`desc`
- `page`、`page_size`（默认 1 / 10，上限 100）

### 借出校验规则

1. 用户存在且 `enabled=1`
2. **信用积分 ≥ 60**（低于准入分返回 1010）
3. 工具 `available >= quantity`
4. `expected_return_date >= 当天`
5. 同一用户未归还（`status=borrowed`）借用单数 < 5

### 归还规则

- 记录 `actual_return_date` 与 `condition`（good/damaged/lost）
- 自动计算 `overdue_days = max(0, 实际 - 预计)` 天
- `condition` 为 `damaged` 或 `lost` 时**必须**填写 `remark`
- `good` 归还恢复全部库存；`lost` 不恢复库存
- 已归还的单据再次归还返回 1007

### 信用积分规则（迭代三）

新用户初始化积分 **100**，等级划分：

| 积分区间 | 等级 |
| -------- | ---- |
| ≥ 90 | excellent（优秀） |
| 70–89 | good（良好） |
| 60–69 | normal（正常） |
| < 60 | low（较差） |

归还时按以下规则在同一事务内生成积分流水：

| 场景 | 流水类型 | 积分变化 |
| ---- | -------- | -------- |
| 按期完好归还（未逾期） | `reward` | +5 |
| 逾期归还（任意状态） | `penalty_overdue` | -2×逾期天数（单笔上限 -20） |
| 损坏归还（damaged） | `penalty_damaged` | -15 |
| 丢失归还（lost） | `penalty_lost` | -40 |

- 逾期且损坏/丢失会同时产生两条流水（罚分累加）
- 逾期时不再发放完好奖励
- 积分不会降至负数（下限为 0）
- 借出准入分：**≥ 60** 方可借出，低于则返回错误码 1010
- 用户详情（`GET /users/{id}`）返回当前 `score` 与 `credit_level`

#### 已知缺陷（迭代三预置，未修复）

| 编号 | 缺陷 | 说明 |
| ---- | ---- | ---- |
| (a) | 积分流水类型筛选未作用于分页总数 | `GET /credit/transactions?type=` 时，返回的 `items` 已按类型过滤，但 `page.total` 仍统计该用户全部流水 |
| (b) | 信用排行同分用户排序不稳定 | `GET /credit/ranking` 仅按 `score DESC` 排序，同分用户无次级排序键，顺序不确定 |
| (c) | 人工调整审计日志遗漏调整原因 | `POST /credit/adjust` 的审计日志只记录 `delta`，不记录调用方提交的 `reason` |

对应缺陷用例见 `internal/credit_test.go`：`TestCreditTransactions_TypeFilterNotAppliedToTotal`、`TestCreditRanking_TiedScoresUnstable`、`TestAdjustCredit_AuditOmitsReason`。

## curl 示例

```bash
# 健康检查
curl -s http://localhost:8101/health | jq

# 新建用户
curl -s -X POST http://localhost:8101/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"张三","phone":"13800000000","enabled":true}' | jq

# 新建工具（分类 1 来自种子数据）
curl -s -X POST http://localhost:8101/api/v1/tools \
  -H 'Content-Type: application/json' \
  -d '{"name":"冲击电钻","category_id":1,"total":5,"description":"12V 锂电"}' | jq

# 工具列表：名称+可借+分页+排序
curl -s 'http://localhost:8101/api/v1/tools?name=电钻&available=true&sort_by=total&order=desc&page=1&page_size=10' | jq

# 借出
curl -s -X POST http://localhost:8101/api/v1/borrows \
  -H 'Content-Type: application/json' \
  -d '{"user_id":1,"tool_id":1,"quantity":1,"expected_return_date":"2026-08-20","remark":"装修借用"}' | jq

# 归还（损坏必须带备注）
curl -s -X POST http://localhost:8101/api/v1/borrows/1/return \
  -H 'Content-Type: application/json' \
  -d '{"condition":"good","actual_return_date":"2026-08-19"}' | jq

# 统计
curl -s http://localhost:8101/api/v1/stats/today-due | jq
curl -s http://localhost:8101/api/v1/stats/overdue | jq
curl -s 'http://localhost:8101/api/v1/stats/popular-tools?limit=5' | jq

# 用户信用详情
curl -s http://localhost:8101/api/v1/users/1/credit | jq

# 积分流水（按类型筛选）
curl -s 'http://localhost:8101/api/v1/credit/transactions?user_id=1&type=reward&page=1&page_size=20' | jq

# 人工调整积分
curl -s -X POST http://localhost:8101/api/v1/credit/adjust \
  -H 'Content-Type: application/json' \
  -d '{"user_id":1,"delta":-20,"reason":"违规操作"}' | jq

# 信用排行
curl -s 'http://localhost:8101/api/v1/credit/ranking?limit=10' | jq

# 操作记录
curl -s 'http://localhost:8101/api/v1/logs?page=1&page_size=20' | jq
```

## Docker 构建、挂载与启动

多阶段 Dockerfile，`CGO_ENABLED=0` 纯 Go 编译，静态二进制，不依赖任何 CPU 指令，
原生支持 `linux/arm64`（Apple M）与 `linux/amd64`。

```bash
# 构建（当前架构）
docker build -t community-tool-api:latest .

# 跨平台构建 amd64（在 Apple M 上）
docker buildx build --platform linux/amd64 -t community-tool-api:amd64 --load .

# 启动：挂载 /data 持久化 SQLite，映射 8101
docker run -d --name cta \
  -p 8101:8101 \
  -v cta-data:/data \
  community-tool-api:latest

# 查看日志 / 健康检查
docker logs cta
curl -s http://localhost:8101/health
```

SQLite 文件位于容器内 `/data/community.db`，通过命名卷 `cta-data` 持久化；
重启容器数据不丢失。需要备份时直接拷贝该文件即可。

## 测试与格式化

```bash
go fmt ./...
go vet ./...
go test ./... -v
```
