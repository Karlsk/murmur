-- +goose Up
CREATE TABLE skills (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name         text        NOT NULL,
    description  text        NOT NULL DEFAULT '',
    body         text        NOT NULL,
    content_hash text        NOT NULL,
    version      integer     NOT NULL DEFAULT 1,
    enabled      boolean     NOT NULL DEFAULT true,
    created_by   text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_skills_name ON skills (name);

COMMENT ON TABLE  skills IS '可复用 SKILL.md 运维作业指导书资产，支持渐进披露加载';
COMMENT ON COLUMN skills.id IS '主键 ID（自增代理主键）';
COMMENT ON COLUMN skills.name IS '全局唯一技能标识（小写字母/数字/连字符），供 use_skill 工具引用';
COMMENT ON COLUMN skills.description IS '技能一句话用途摘要（用于 System Prompt 极简目录索引，不注入正文）';
COMMENT ON COLUMN skills.body IS '完整 SKILL.md 正文，数据库为唯一事实源';
COMMENT ON COLUMN skills.content_hash IS 'body 正文 SHA-256 十六进制摘要，用于变更检测与版本审计';
COMMENT ON COLUMN skills.version IS '资产版本号（初始为 1，仅 body 或 description 变更时递增）';
COMMENT ON COLUMN skills.enabled IS '可逆启用开关（false 时 ResolveForAgent 自动过滤且禁止 use_skill 加载）';
COMMENT ON COLUMN skills.created_by IS '创建者用户名（取自登录上下文，无登录态时为空串）';
COMMENT ON COLUMN skills.created_at IS '创建时间（UTC）';
COMMENT ON COLUMN skills.updated_at IS '最后更新时间（UTC）';

-- +goose Down
DROP TABLE IF EXISTS skills;
