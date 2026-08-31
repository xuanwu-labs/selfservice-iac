# identity 契约（占位）

MVP 阶段无独立身份服务：前端本地身份（右上角头像下拉），后端由
Connect Auth 中间件读取 `X-Aether-User` 请求头（见
server/internal/middleware/connect.go）。

Phase 2 将在此落地 OIDC/SCIM 契约（登录、token 校验、用户/组同步），
替换请求头约定。设计见 openspec docs 06-信任边界。
