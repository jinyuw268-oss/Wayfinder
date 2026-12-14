# Push 规则（贴进项目根目录 AGENTS.md，agent 每次 push 前照此执行）

## 只 push 这些

- 源代码、测试代码
- README / LICENSE / CHANGELOG
- 依赖清单与锁文件（package.json、package-lock.json、pyproject.toml、uv.lock 等）
- 配置模板 .env.example（只写变量名，绝不写真值）
- CI 配置、Dockerfile、构建脚本
- 正式用户文档（docs/）
- 本文件 AGENTS.md、ARCHITECTURE.md、ROADMAP/TODO（接手说明书，故意 push）

## 绝不 push（.gitignore 挡住，push 前 git status 复查）

- .env、密钥、token、证书
- node_modules / .venv / **pycache** 等依赖与缓存
- dist / build / target 等构建产物
- 日志、本地数据库、临时文件、截图
- 个人 IDE 设置
- agent 过程文档、草稿、调试输出、本地笔记

## push 前三步（agent 必须做，不许 git add . 一股脑全推）

1. git status --short，逐项确认每个文件属于上面「只 push」清单
2. git diff --cached 扫一遍有没有密钥、token、个人路径、过程文档混进来
3. 有不确定的文件：先停下问维护者，不要先推了再说

## 公开版补充限制

只发布可独立构建的脱敏源码及必需的依赖清单、许可、构建脚本、使用说明和本文件。排除测试、样本、订阅、节点、运行配置、私人标识和内部开发历史。安装包和对应源码归档仅随 Release 发布。
