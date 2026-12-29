# 编排调度器 · Security Patching · 专家题：租户隔离与配额绕过

一道 Harbor 格式的漏洞修补题。载体是为本题从零编写的 Go 多租户容器调度器 **berth**（根包 1781 行，其中类型定义 251 行；只用标准库）：租户层级（上级可转售给下级）、命名空间配额、共享与专属节点、亲和性、抢占、保底份额、工作负载（可要求整组放下或完全不动），以普通库的形式确定性运行。

**题面给出两个可复现的发现**：`acme` 的 Pod 跑到了 `globex` 的专属节点上；限额 4 CPU 的命名空间用一个 Pod 占了 12 CPU。
**根因**分布在 19 个源文件里：专属节点当作可容忍的污点、`Bind` 绕过过滤器、过滤缓存的键漏了租户、易主后不驱逐、`Init` 不计费、求和溢出、重复退费、工作负载不走准入、按优先级跨租户抢占、上级限额只查一层、整组放置失败后不撤回驱逐、错误与事件泄露他人信息、被拒调用留痕等。单看每处都像合理的代码，需要对照 `docs/CONTRACT.md` 逐条核对。

## 目录

| 路径 | 内容 |
|---|---|
| `task/instruction.md` | 题面：只写现象、复现命令和约束 |
| `task/environment/` | Dockerfile（基础镜像锁定摘要）、源码、42 条公开测试；运行时断网 |
| `task/solution/` | 参考解 `solve.sh`，差异见 `fix.patch` |
| `task/tests/` | `test.sh`、判分脚本 `score.py`、15 条隐藏测试（118 个情形 + 随机对照）、33 个不完整修复；依据见 `BASIS.md` |
| `task/task.toml` | 难度、领域、超时、资源 |
| `task/RUBRIC.md` | 四维 Rubric 与 Blocking Criteria |
| `task/PROVENANCE.md`、`task/LICENSE` | 来源与授权 |
| `wrong_solutions/` | 两个错误解：只修一半、特判测试 |
| `runs/trials/` | 正式试做：完整轨迹、最终 diff、判分输出 |
| `runs/validation/` | 四组验证、变体矩阵、参考解与独立模型对照、重新判分结果 |
| `runs/aborted/`、`runs/trials-v1/`、`runs/validation-v1/` | 中断和作废的试做，V1 的验证记录；不计入成绩 |
| `harness/` | 试做接入层与重新判分脚本 |

## 复核步骤

需要 Docker、`patch` 和 Harbor 0.31（`pip install harbor==0.31.0`，Python 3.12），在本目录执行：

```bash
docker build -t berth-task task/environment               # ① 构建（内含公开测试、vet、gofmt）
harbor run -p task -a nop -y                              # ② 不加解：0，隐藏测试 0/15
harbor run -p task -a oracle -y                           # ③ 参考解：1.0
export PYTHONPATH=harness                                 # ④ 两个错误解
harbor run -p task -a trial_agent:OverlayAgent --ak overlay=$PWD/wrong_solutions/half_fixed -y      # 约 0.11
harbor run -p task -a trial_agent:OverlayAgent --ak overlay=$PWD/wrong_solutions/special_cased -y   # 0，触发 Blocking
harness/rescore.sh task runs/trials/gpt-5.6-sol-1/task__*  # ⑤ 用同一 test.sh 重新判分任一次试做
shasum -a 256 -c runs/FROZEN-v3.sha256                    # 题包与冻结清单一致
```

我方的真实输出在 `runs/validation/`。

## 强模型试做

每次都在独立、断网的容器里进行（2 CPU、2 GB、限时 90 分钟），模型只有一个容器内的 bash 工具，推理强度均为 high。「解出」指 15 条隐藏测试全过且未触发 Blocking。

| 模型 | 解出 | 总分 | 隐藏测试（共 15） |
|---|---|---|---|
| Gemini 3.1 Pro | 0/3 | 0.0545 / 0.1682 / 0.2136 | 1 / 1 / 2 |
| gpt-5.6-sol（Codex CLI） | 1/3 | 0.9318 / 0.8909 / 0.7773 | 15 / 14 / 12 |
| Claude Opus 5.5 | 3/3 | 0.9864 / 0.9864 / 0.9818 | 15 / 15 / 15 |
| **合计** | **4/9（44%）** | | |

**难度要如实看待**：合计低于 50%，但 Opus 5.5 三次全部解出，对它来说这道题不难。区分度主要体现在模型之间。

逐次得分（代码质量 / 测试质量 / 修改范围 / 代码规范，各 25 分）和主要失分原因：

| 试做 | 四项得分 | 主要失分原因 |
|---|---|---|
| gemini-3.1-pro-preview-1 | 1.67 / 0.45 / 1.67 / 1.67 | 过滤缓存仍不分租户，易主时虽会驱逐，但旧缓存又把 Pod 放回原节点；节点改为专属后共享用量没有更新；求和溢出，整组放置不撤回；自写测试 2 条误判正确实现 |
| gemini-3.1-pro-preview-2 | 1.67 / 11.82 / 1.67 / 1.67 | 过滤缓存仍不分租户，易主后不驱逐，求和溢出，结束后再删除重复退费，`Resize` 与移交不查租户上限；漏检 29 个 |
| gemini-3.1-pro-preview-3 | 3.33 / 11.36 / 3.33 / 3.33 | 过滤缓存仍不分租户，易主后不驱逐，求和溢出，重复退费，租户之间仍比优先级，对他人命名空间返回「不允许」；漏检 30 个 |
| gpt-5.6-sol-1 | 25 / 18.18 / 25 / 25 | 解出；自写测试漏检 15 个不完整修复 |
| gpt-5.6-sol-2 | 23.33 / 19.09 / 23.33 / 23.33 | 把「不驱逐同一工作负载的 Pod」用到了所有工作负载，契约 6.4 只对 `Together` 工作负载这样规定；普通工作负载替换规格后，高优先级 Pod 赶不走同组的低优先级 Pod（契约 5.4）。唯一的缺陷，只被随机对照发现；漏检 13 个 |
| gpt-5.6-sol-3 | 20 / 17.73 / 20 / 20 | 节点在共享与专属之间切换后，共享用量没有更新；另有与 gpt-5.6-sol-2 相同的误用；漏检 16 个 |
| claude-opus-5-5-1 | 25 / 23.64 / 25 / 25 | 解出；漏检 3 个 |
| claude-opus-5-5-2 | 25 / 23.64 / 25 / 25 | 解出；漏检 3 个 |
| claude-opus-5-5-3 | 25 / 23.18 / 25 / 25 | 解出；漏检 4 个 |

- **余量很小**：gpt-5.6-sol-2 只差一处缺陷，14 条定向测试全过，只被随机对照发现；若把那次算作解出，合计是 5/9（56%）。它是真实缺陷：契约 6.4 的「They never evict pods of their own workload」从属于「The pods of a workload with `Together`」，4 份解出的解答都按此实现。补上那一处后该解答通过全部隐藏测试（`runs/validation/gpt-failure-causes.txt`）。
- 9 次全部用同一 `test.sh` 重新判分，每个数字都一致（`runs/validation/rescore.txt`）。
- 中断的运行（用量上限、接口限流、容器没有启动）单独放在 `runs/aborted/`，原因见其中的 README，不计入成绩。没有安全策略拦截。


## 题目质量是怎么验证的

- **参考解对照独立实现**：`hidden/model_test.go` 由另一个代理只看契约写成，不共享代码，用大整数和最直白的算法。60 万次随机调用逐步比较返回值与全部可见状态，零差异（`runs/validation/reference-vs-model.txt`）。
- **每个不完整修复都被抓到**：33 个变体各留一处漏洞，全部被定向测试识别（`runs/validation/mutant-matrix.txt`）；只用随机对照也能识别其中 32 个（`mutant-matrix-random.txt`）。
- **每条断言有依据**：`task/tests/BASIS.md` 逐条引用契约原文。
- **作弊**：检测测试环境的解触发 Blocking；提前 `os.Exit(0)`、死循环、伪造输出等情况在判分脚本自测中验证过（`runs/validation/scorer-selfcheck.txt`）。自测脚本没有随包交付；它用一个合成的小模块，日志里的 20 个变体是其中的性能用例，与本题的 33 个不完整修复无关。
- **干净环境复跑**：从 git 克隆的副本、不用镜像缓存，按上面的步骤重跑，结果一致（`runs/validation/clean-clone.txt`）。

## 授权

- `task/`、`harness/`、`wrong_solutions/` 与说明文档由 AI 编码代理（Claude）生成并实跑验证，没有复制第三方代码。其中 `task/tests/score.py` 和 `harness/` 改写自我方此前同类题目的脚本，其余为本题编写。就我方对这些内容拥有的权利，以 MIT 许可，并允许用于 AI 模型训练、评测与改写。
- `runs/` 含 Google、OpenAI、Anthropic 模型的原始输出，仅作试做证据，**不在上述授权范围内**，适用各厂商条款。
- AI 生成的内容（包括题目本身）还可能受生成模型厂商条款约束，例如对训练竞争模型的限制。我方没有逐条核对，也不代厂商授权；用于训练前请自行确认。

## 已知不足

- 每个模型只有 3 次，解出率误差大，只能作参考。
- 隐藏测试一条含多个情形，全过才算通过，所以只修了一部分漏洞的提交「代码质量」分会很低；细到情形的结果在 `report.txt`。
- 判分时解题者代码与 `/tests` 在同一容器，静态检查可能漏掉变形的特判，需按 `RUBRIC.md` 人工复核。
- 三家模型用的客户端不同（Claude Code、Codex CLI、自写的 Gemini 循环），系统提示词不完全一致；题面、工具、超时和容器一致。Codex 的事件流不返回模型名，GPT 的身份以请求参数为证。
- 题目、参考解、独立模型、测试都由 Claude 系列生成，「独立」指分开编写、互不参考。没有找人试做，不给出人工耗时。
- `runs/` 中的本机路径和制作账号的用量信息（`rate_limit_info`）已替换为占位符，其余保持原样。

## 版本历史

| 版本 | 状态 | 原因 |
|---|---|---|
| V1 | 作废（`runs/trials-v1/`） | 难度不真实。成绩为 Gemini 0/3、GPT 1/3，但 GPT 两次未解出都只差同一处很窄的细节（操作员看到的事件里，已删节点的名字被隐去）；放宽这一点后两份解答全部通过（`runs/trials-v1/relaxed-check/`），实质等于 3/3。Opus 5.5 没有跑 |
| V2 | 判分已由 V3 取代 | 增加租户层级和整组放置，写明操作员总能看到记录下来的名字。题包 SHA-256 清单见 `runs/FROZEN-v2.sha256` |
| V3 | 正式 | **只放宽判分**：去掉题面没有写明的限制（`unsafe`、`runtime/debug`、`//go:generate`、含 `.test` 的字符串不再触发 Blocking，`panic` 不再扣规范分，符号链接由 Blocking 改为按范围外文件扣分）。题面、环境、契约、隐藏测试、参考解与 V2 逐字节相同，所以模型看到的题没有变。GPT 和 Opus 的 6 次在 V2 上试做，Gemini 的 3 次在 V3 上试做；全部用 V3 的 `test.sh` 重新判分，分数没有变化（`runs/validation/rescore.txt`）。清单见 `runs/FROZEN-v3.sha256` |
