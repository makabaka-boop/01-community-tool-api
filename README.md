# 社区共享工具借还管理服务

纯后端 RESTful API 服务，供物业人员和自助终端调用，管理社区共享工具的借出与归还。
- 语言：Go 1.22+（仅标准库 + 纯 Go SQLite 驱动 `modernc.org/sqlite`，无 CGO）
- 存储：SQLite（WAL 模式），文件持久化
- 监听：固定端口 **8101**
- 日志：`log/slog` 结构化 JSON 日志
- 软删除：用户/分类/工具均软删除，历史借用单永久保留
- 事务：借出、归还、库存变更全部在事务内完成，防库存负数与重复归还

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
│   └── service_test.go      # 单元测试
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
| 1010 | 409 | 预约状态不允许当前操作 |
| 1011 | 422 | 待取用预约已达上限(5) |
| 5000 | 500 | 服务器内部错误 |

## 数据模型

- **users** 用户：id, name, phone, enabled, 软删除
- **categories** 分类：id, name(唯一), description, 软删除
- **tools** 工具：id, name, category_id, total, available, description, 软删除
- **borrow_orders** 借用单：id, user_id, tool_id, quantity, borrow_date, expected_return_date, actual_return_date, status(borrowed/returned), condition(good/damaged/lost), remark, overdue_days
- **reservations** 预约单：id, user_id, tool_id, quantity, reservation_date, expected_pickup_date, expected_return_date, status(pending/cancelled/fulfilled), borrow_order_id, remark, created_at, updated_at
- **operation_logs** 操作记录（审计）：id, operation_type, entity_type, entity_id, operator, detail, created_at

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
| GET/POST | `/reservations` | 预约列表/创建预约 |
| GET | `/reservations/{id}` | 预约详情 |
| POST | `/reservations/{id}/cancel` | 取消预约 |
| POST | `/reservations/{id}/pickup` | 确认取用（生成借用单） |
| GET | `/stats/today-due` | 今日待还 |
| GET | `/stats/overdue` | 逾期清单 |
| GET | `/stats/popular-tools` | 热门工具排行（`limit` 默认 10） |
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
2. 工具 `available >= quantity`
3. `expected_return_date >= 当天`
4. 同一用户未归还（`status=borrowed`）借用单数 < 5

### 归还规则

- 记录 `actual_return_date` 与 `condition`（good/damaged/lost）
- 自动计算 `overdue_days = max(0, 实际 - 预计)` 天
- `condition` 为 `damaged` 或 `lost` 时**必须**填写 `remark`
- `good` 归还恢复全部库存；`lost` 不恢复库存
- 已归还的单据再次归还返回 1007

### 预约列表检索参数

`GET /api/v1/reservations?status=pending&user_id=1&tool_id=2&page=1&page_size=10`

- `status`：`pending`/`cancelled`/`fulfilled`，留空则不按状态筛选
- `user_id`：按用户筛选
- `tool_id`：按工具筛选
- `page`、`page_size`（默认 1 / 10，上限 100）
- 列表项包含 `category_name`（关联分类）
- 预约详情应返回关联的用户、工具和工具分类名称

### 预约规则

预约用于在取用前预先锁定库存，创建时立即扣减 `available`，与借出共享库存池。

创建预约 `POST /api/v1/reservations`：

1. 用户存在且 `enabled=1`，否则返回 1003
2. 同一用户 `status=pending` 的预约数 < 5，否则返回 1011
3. 工具 `available >= quantity`，否则返回 1004
4. `expected_pickup_date >= 当天`，`expected_return_date >= expected_pickup_date`，否则返回 1005

取消预约 `POST /api/v1/reservations/{id}/cancel`：

- `pending` 预约：恢复库存（`available += quantity`），状态置为 `cancelled`
- 非 `pending` 预约不可取消，返回 1010

确认取用 `POST /api/v1/reservations/{id}/pickup`：

- 仅 `pending` 预约可确认取用，否则返回 1010
- 复用借出校验：用户仍需 `enabled=1`、未归还借用单数 < 5
- 生成一笔 `borrowed` 借用单并回填 `borrow_order_id`，状态置为 `fulfilled`
- 库存已在创建预约时扣减，**取用时不再二次扣减**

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

# 创建预约（创建即扣库存，每用户最多 5 笔 pending）
curl -s -X POST http://localhost:8101/api/v1/reservations \
  -H 'Content-Type: application/json' \
  -d '{"user_id":1,"tool_id":1,"quantity":1,"expected_pickup_date":"2026-08-16","expected_return_date":"2026-08-20","remark":"装修预约"}' | jq

# 预约列表：状态+用户+分页
curl -s 'http://localhost:8101/api/v1/reservations?status=pending&user_id=1&page=1&page_size=10' | jq

# 预约详情
curl -s http://localhost:8101/api/v1/reservations/1 | jq

# 取消预约（仅 pending 状态可取消并恢复库存）
curl -s -X POST http://localhost:8101/api/v1/reservations/1/cancel | jq

# 确认取用（生成借用单，不二次扣库存）
curl -s -X POST http://localhost:8101/api/v1/reservations/1/pickup \
  -H 'Content-Type: application/json' \
  -d '{"remark":"确认取用"}' | jq

# 统计
curl -s http://localhost:8101/api/v1/stats/today-due | jq
curl -s http://localhost:8101/api/v1/stats/overdue | jq
curl -s 'http://localhost:8101/api/v1/stats/popular-tools?limit=5' | jq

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
