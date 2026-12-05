# 邮箱现代化登录

独立 MySQL 版与 KnowTrace 内嵌 PostgreSQL 版同步以下认证 API：

- 注册可提交 `email`；邮箱规范化为小写并唯一。KnowTrace 前端要求新注册必填邮箱，旧客户端不提交邮箱时仍可注册用户名账号。
- 登录支持 `identifier`，可为邮箱或用户名；旧 `username` 字段继续兼容。标识同时匹配不同账号时拒绝登录。
- `POST /api/v1/auth/email/verify` 验证邮箱；链接 token 24 小时有效、单次使用，数据库只保存哈希，重发使旧 token 失效。
- `POST /api/v1/auth/password/forgot` 只向已验证邮箱发送重置邮件，并保持防枚举响应。
- `POST /api/v1/auth/password/reset` 使用 1 小时、单次 token 重置密码，并撤销全部刷新令牌、递增 `auth_version`。
- `PUT /api/v1/users/me/email` 需当前密码；修改后重置验证状态并发送验证邮件。
- `POST /api/v1/users/me/email/verification` 重发验证邮件。

部署前先执行 migration `00007_add_email_auth.sql`，再配置 SMTP 环境变量并部署新版服务。变量为 `SMTP_HOST`、`SMTP_PORT`、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_FROM`、`SMTP_TLS_MODE`、`AUTH_PUBLIC_BASE_URL`。未配置 SMTP 时接口明确返回未配置/未发送状态，不伪造发送成功；真实密码只放部署平台 Secret。
