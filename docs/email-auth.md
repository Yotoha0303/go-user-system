# 邮箱现代化登录

独立 MySQL 版与 KnowTrace 内嵌 PostgreSQL 版同步以下认证 API：

- 注册可提交 `email`；邮箱规范化为小写并唯一。KnowTrace 前端要求新注册必填邮箱，旧客户端不提交邮箱时仍可注册用户名账号。
- 登录支持 `identifier`，可为邮箱或用户名；旧 `username` 字段继续兼容。标识同时匹配不同账号时拒绝登录。
- `POST /api/v1/auth/email/verify` 验证邮箱；链接 token 24 小时有效、单次使用，数据库只保存哈希，重发使旧 token 失效。
- `POST /api/v1/auth/password/forgot` 只向已验证邮箱发送重置邮件，并保持防枚举响应。
- `POST /api/v1/auth/password/reset` 使用 1 小时、单次 token 重置密码，并撤销全部刷新令牌、递增 `auth_version`。
- `PUT /api/v1/users/me/email` 需当前密码；修改后重置验证状态并发送验证邮件。
- `POST /api/v1/users/me/email/verification` 重发验证邮件。


## 发信配置

Render Free 会封 SMTP 的 25/465/587 出站端口，必须使用 Resend、SendGrid 或 Brevo HTTPS API（443）；SMTP 只保留给付费 Render 或自托管。

Resend（生产需验证自有域名，不要把 `onboarding@resend.dev` 当生产发件人；该测试地址只能给账号本人）：

```text
EMAIL_PROVIDER=resend
EMAIL_API_KEY=
EMAIL_FROM=KnowTrace <no-reply@your-verified-domain.example>
AUTH_PUBLIC_BASE_URL=https://your-knowtrace-domain.example
```

SendGrid（需 verified sender 或已验证域名）：

```text
EMAIL_PROVIDER=sendgrid
EMAIL_API_KEY=
EMAIL_FROM=KnowTrace <no-reply@your-verified-domain.example>
AUTH_PUBLIC_BASE_URL=https://your-knowtrace-domain.example
```

Brevo（需先在 Brevo 注册并验证发件人；使用已认证域名时，`EMAIL_FROM` 的域名必须与认证域名一致）：

```text
EMAIL_PROVIDER=brevo
EMAIL_API_KEY=<secret>
EMAIL_FROM=KnowTrace <no-reply@your-verified-domain.example>
AUTH_PUBLIC_BASE_URL=https://your-knowtrace-domain.example
```

付费 Render / 自托管可设置 `EMAIL_PROVIDER=smtp` 并配置 `SMTP_HOST`、`SMTP_PORT`、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_FROM`、`SMTP_TLS_MODE`。兼容旧配置：未设置 `EMAIL_PROVIDER` 但设置了 `SMTP_*` 时按 SMTP 处理；`EMAIL_FROM` 优先于 `SMTP_FROM`。

部署顺序：备份认证数据库 → 执行 migration `00007_add_email_auth.sql` → 在 Render 配置 `EMAIL_PROVIDER`、`EMAIL_API_KEY`、`EMAIL_FROM`、`AUTH_PUBLIC_BASE_URL` → 部署新版服务 → 验证旧用户名登录 → 用测试邮箱完成注册、验证、邮箱登录、忘记密码与重置全流程。未完整配置 provider 时接口明确返回未配置/未发送状态，不伪造发送成功；API key 和 SMTP 密码只放部署平台 Secret，不写入仓库或聊天。
