-- 0001_init: 基础表。其余表随各自里程碑的迁移文件加入。
-- 设计文档第 13 节：settings。

CREATE TABLE settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);


