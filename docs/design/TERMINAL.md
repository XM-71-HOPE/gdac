# CLI 与 TUI 设计约定

GDAC 的终端面向两类使用场景。人在工作站或手机 SSH 上查看集群、调整任务，脚本和 agent 在相同的权限下调用 CLI。两种入口共享字段含义、目标解析、校验和操作结果。具体命令和按键见[使用说明](../../OPERATIONS.md#help-and-terminal-reports)，对应测试见[开发记录](../../DEVELOPMENT.md#additional-end-to-end-checks)。

## 命令分层与节点选择

CLI 和 TUI 命令栏共用命令目录与解析规则。参见[使用说明](../../OPERATIONS.md#updating-cli-scripts)。

自 Alpha 4 起，`gdac --version` 与 `gdacd --version` 分别读取当前可执行文件中的版本与提交号。`--json --version` 保留 `revision` 和 `modified` 字段，新增 `version`。`gdacd --help` 说明前台运行、节点目录选择和后台管理入口。查询帮助和版本无需初始化节点，也不能启动服务。要确认正在运行的进程是否已切换版本，仍需核对实际启动路径和重启情况。

**Job 是默认操作对象。** 提交、查询和控制任务直接用顶层命令，不要求再写一层 `job`，也不为每个动词维护两套并行语法。默认对象类型不代表默认选中某个任务。`pause JOB` 等操作仍须指定对象。`job JOB` 保留单任务查询的含义，任务名无需避开 `pause`、`cancel` 等动词。

| 操作范围 | 语法示例（省略 `gdac`） |
| --- | --- |
| 本机服务和全局视图 | `init`、`start`、`stop`、`status`、`tui`、`plan --live` |
| 任务 | `check FILE`、`submit FILE`、`jobs`、`job JOB`、`pause JOB`、`resume JOB`、`cancel JOB`、`logs JOB` |
| 产物交付 | `job export JOB NEW_DIR`、`job publish JOB SUBDIR REF`、`job retry-publish JOB REF`、`job abandon-publish JOB REF` |
| 包和副本 | `package export REF NEW_DIR`、`package list`、`package transfer REF --to NODE`、`package rm REF --node NODE`、`package prune --node NODE --auto`、`package forget --broken --node NODE` |
| 网络成员 | `network invite`、`network join`、`network leave`、`network remove NODE`、`network forget NODE` |
| 设备详情与设置 | `node inspect NODE`、`node sharing NODE on` |
| [Package Roots](FILES_AND_ENVIRONMENT.md#package-roots)（自 Alpha 3 起） | `node roots list --node NODE`、`node roots add PATH`、`node roots remove PATH` |
| 本地模板 | `template list`、`template show NAME`、`template edit NAME` |

`package rm` 指定某台机器上的一份副本，`package prune` 按保护规则筛选可清理的副本，`network remove` 让成员退出网络。三者不互为别名。命令分组本身不授予远程删除、绕过副本保护或强制退网的能力。

- [`network forget NODE`](DESIGN.md#主动遗忘失联节点) 在 CLI 中要求键入 `forget`，脚本用 `--yes` 明确确认。TUI 即使带 `--yes` 也要再次键入 `forget`。提示旧命令可能继续执行。
- [`package forget REF --node NODE`](FILES_AND_ENVIRONMENT.md#遗忘损坏副本) 仅解除损坏副本登记，`package forget --broken --node NODE` 默认预览，`--apply` 执行。执行结果不得表示已释放空间。

### 入口和目标

- 全局 `--via NODE` 放在命令前，指定本次请求使用的 API 入口。省略时，客户端按该操作支持的连接规则选择入口。入口不改变调用者身份、任务放置条件或操作对象。
- 命令内的 `--node NODE` 只表示该操作的节点范围。`jobs --node rent` 筛选最近一次执行位于 rent 的任务，`package list --node rent` 筛选 rent 的副本及相关传输。已有明确对象位置的命令直接使用位置参数或方向选项，如 `node inspect rent` 和 `package transfer REF --to rent`。
- 显式入口不可用、目标不可达或组合不受支持时，报告错误。不能把目标改成入口，也不能把 Worker 或 Entry 当作投票节点。省略筛选条件的目录查询仍返回整个可见目录。

| 操作 | 旧语法（已拒绝） | 当前语法 |
| --- | --- | --- |
| 经 desk 查询 rent 上的任务 | `gdac --node desk jobs --node rent` | `gdac --via desk jobs --node rent` |
| 经 desk 查询 rent 的副本和传输 | `gdac --node desk storage --node rent` | `gdac --via desk package list --node rent` |
| 经 desk 查询全网目录 | `gdac --node desk storage` | `gdac --via desk package list` |

### Runtime 的本机操作

- `gdac runtime check NAME` 和 `gdac runtime check --all` 在执行节点本地调用。运行中由守护进程检查，停机时由调用进程预检。两者均支持把 `--dir NODE_DIR` 放在选择器之后。结果按 `runtimes.NAME.status` 判断，检查完成返回 0，报告中可以有不可用项。单个 Job 的 `gdac check --details` 只读上次报告，条件不满足时给出 `blocked` 和 `runtime_unavailable`。
- 内置的 `gdac runtime setup NAME` 返回已配置。本地 root 在停机时可通过 `gdac node allow-unsandboxed on` 或 `off` 设置本机策略。上述本机操作均不支持 `--via` 和 TUI 命令栏。命令栏只在 `help` 下补全这些操作。手动输入后，提示改用本机终端，不提交也不写入命令历史。远端用户可用 `gdac node inspect NODE` 或 TUI 节点详情查看最近上报的检测结果。

### 自动化与迁移

迁移脚本时按操作对象更新。下表省略 `gdac`，左列仅用于识别旧命令。

| 已停用的写法 | 当前写法 |
| --- | --- |
| `network`、`invite`、`join`、`leave` | `network list`、`network invite`、`network join`、`network leave` |
| `remove NODE`、`revoke NODE` | `network remove NODE`、`network revoke NODE` |
| `access NODE LEVEL`、`recover` | `network access NODE LEVEL`、`network recover` |
| `node NODE`、`node NODE SETTING VALUE` | `node inspect NODE`、`node SETTING NODE VALUE` |
| `--node NODE gc` | `node gc NODE` |
| `storage [REF]` | `package list [REF]`，查询单个版本也可用 `package inspect REF` |
| `link`、`import`、`unlink`、`verify` | 在原动词前加 `package`，用 `--node NODE` 指定本地副本的位置 |
| `pin REF true`、`pin REF false` | `package pin REF`、`package unpin REF` |
| `allow-auto`、`transfer`、`prune` | `package allow-auto`、`package transfer`、`package prune` |
| `template`、`templates`、`template remove NAME` | `template list`、`template list`、`template rm NAME` |

节点 ID 可能与设置名重名。例如 `node sharing labels on` 按新旧顺序可以修改两台不同的机器。此时拒绝执行，用 `node sharing -- labels on` 表示修改名为 `labels` 的节点。命令栏按 Tab 补全命令或子命令。

脚本可统一组装 `gdac --json --via ENTRY`，再追加命令和业务参数。切换入口只能改变连接路径。验收时用两个不同的入口查询同一目标，在相同权限、相同快照下比较结果。再固定入口、切换筛选目标，确认查询范围独立变化。写操作还要验证目标缺失或冲突时不会误操作入口。

**已直接切换，不设兼容期。** CLI 和 TUI 命令栏识别已替换的旧写法仅用于提示迁移。必须在发出请求或修改文件前拒绝，不能自动改写后执行。CLI 返回非零退出码，迁移提示写入 stderr，`--json` 遵循[机器可读的命令错误](#机器可读的命令错误)约定，stdout 保持为空。

例如，旧命令 `gdac --node desk storage --node rent` 应提示 `Use gdac --via desk package list --node rent instead.` 只有表示入口的全局 `--node` 改为 `--via`。命令内的筛选参数保留原义，不能全局替换。无法唯一确定新写法时，提示对应的帮助入口，不猜测操作目标。

有效命令保留现有的 JSON、退出码、请求去重范围和 TUI 风险确认约定。帮助与补全只展示新语法，参数校验和确认提示按完整命令路径识别动作。

## 任务参数与脚本提交

从 Alpha 4 起，`submit` 和 `check` 共用 Job 参数解析与校验。每次从文件、模板或一段 Shell 脚本中选择一种来源，构造同一种 JobSpec。

```sh
gdac submit train.toml --ram 32GiB --vram 12GiB --gpu-count 2
gdac check @train --gpu-cards top bottom --prefer-node-id desk
gdac submit --ram 1GiB -- 'pwd > outputs/where.txt'
```

### 直接提交脚本

作为分隔符的 `--` 后面必须恰好有一个非空白参数。CLI 将收到的字符串原样用作 `commands.start`。例如，最后一条命令在执行节点上由 `/bin/sh -c` 解释 `pwd > outputs/where.txt`。外层单引号让提交端的 Shell 把重定向符留在脚本内。省略 TOML 不会让任务继承提交终端的工作目录、文件或虚拟环境。现有 Runtime 的工作目录仍是 `/job`。

CLI 和 TUI 命令栏都按分词后的参数个数判断。`-- 'python3 -V'` 合法，`-- python3 -V` 应报错并提示将整段脚本作为一个参数传入。不得把多个参数用空格拼回脚本。客户端不执行脚本来推断名称或检查依赖。`check` 仍然不执行命令、不传包、不准备环境、不预留资源。

只有脚本形式可以省略 Job 名称。`--name` 优先，缺省时自动名称由 `script-` 和根据请求 ID 生成的 12 位十六进制字符组成。用同一请求 ID 重发同一提交时，自动名称必须相同。换脚本重用该 ID 仍然冲突。文件和模板沿用现有名称规则。

TUI 不在命令历史和结果标题中保留内联脚本。`--json submit` 的回执用 `[redacted]` 隐去内联脚本。Job 定义仍保存原文，有权查阅 Job 的用户可以读取脚本。

### 资源要求与偏好

| 字段 | `requires` 必须满足 | `prefers` 优先选择 |
| --- | --- | --- |
| `ram` | `--ram` | — |
| `node.id` | `--node-id` | `--prefer-node-id` |
| `node.labels` | `--node-labels` | `--prefer-node-labels` |
| `gpu.vram` | `--vram`（每张卡） | — |
| `gpu.count` | `--gpu-count`（正整数或 `all`） | — |
| `gpu.cards` | `--gpu-cards`（节点登记的卡名） | — |
| `gpu.vendor` | `--gpu-vendor` | `--prefer-gpu-vendor` |
| `gpu.model` | `--gpu-model` | `--prefer-gpu-model` |
| `gpu.labels` | `--gpu-labels` | `--prefer-gpu-labels` |
| `gpu.same_model` | `--gpu-same-model` | — |
| `gpu.same_as` | `--gpu-same-as JOB` 或 `--gpu-same-as self` | — |

`submit`、`check` 和 TUI 命令栏支持[跟随首次启动的设备](SCHEDULER.md#跟随首次启动的设备)。例如 `gdac submit k.toml --name K24 --gpu-same-as self`，然后 `gdac submit f.toml --require K24:success --gpu-same-as K24`。两个文件仍须各自提供每卡显存。省略 `count` 和 `cards` 时，跨 Job 引用取整组卡，摘要用 `ref` 表示。`--gpu-same-as` 和已有的卡数或卡名条件同时生效。

`check --details` 对尚未首启的上游报告 `unknown` / `gpu_start_pending`，在有在线候选且均未定时退出码为 2。上游关闭仍无首启证据时报告 `blocked` / `gpu_start_missing`。已确定位置时按每个在线节点的空载条件预检。预检不会注册 Job、准备环境或触发传输。

文件或 `@模板` 须出现在第一个多值选项之前。卡名和标签按参数逐项读取，遇下一个选项、脚本分隔符或参数末尾结束，不按逗号拆分。保留 `gdac submit --name train train.toml` 和 `gdac check --details train.toml` 等旧写法。既有的 `--require` 仍声明任务依赖。

命令行只覆盖本次指定的资源和偏好。数组用本次提供的整组值替换，重复提供同一数组选项时合并本次各组值。合并后按 JobSpec 校验，不改写文件或模板。偏好只给合格方案排序，不能凭 GPU 偏好把 CPU 任务变成 GPU 任务。

`count` 和 `cards` 共同表示如何选卡。模板要求两张卡时，`--gpu-cards top bottom` 取代原有数量。反过来，`--gpu-count 2` 解除模板对具体卡名的指定。两种操作都保留每卡显存、型号等其他条件。同一次命令行同时给出两者时拒绝，不按出现顺序取舍。

验收沿用[验收计划](DESIGN_REVIEW.md#验收计划)的 T01（请求重放）、T14（预检无副作用）和 T46（多卡约束）。另测 CLI 与 TUI 中的引号、空脚本、多参数误用，以及双向替换选卡条件后原模板不变。

## 信息放在哪里

| 用户想知道什么 | CLI | TUI |
| --- | --- | --- |
| 现在有多少可用算力，有没有异常 | `status` | Overview |
| 哪些任务还需要关注 | `jobs` | Jobs 默认的 Open 视图 |
| 过去发生了什么 | `jobs --closed`、`jobs --all`、`--since` | Jobs 的 `f` 筛选和 `a` 切换 |
| 为什么某项任务还在等 | `job JOB`，兼容 `status JOB` | Jobs 选中后按 `l` |
| 谁在线、哪张卡在忙 | `nodes`、`node inspect NODE` | Nodes 及详情、Overview |
| 谁是网络成员，客户端有什么权限，邀请有没有兑换 | `network list` | `:network list`、Nodes 详情 |
| 哪些定义可以复用 | `template list`、`template show` | Templates |

- 总览显示汇总、需要留意的例外和下一步查询入口。列表用于横向比较。长文本、完整 ID、命令和逐卡读数放在详情里。增加可选字段时，先考虑详情和搜索，避免每项信息都占一列。
- Open 和 Closed 取决于最终结果。暂停、被抢占或执行状态未知的任务仍属 Open。成功、失败、取消均属 Closed。任务关闭与资源释放分开显示。
- “最近”按 `closed_at` 统计客户端当前时刻往前 24 小时，左开右闭。旧记录缺失时间时，保留在历史列表，排在有时间的记录之后，排除在时间窗口外。任何人的查看、筛选、退出都不改变他人的结果。筛选只影响本会话的可见行。
- [节点在线与算力就绪](DESIGN.md#节点在线与算力就绪)分别展示。`status` 统计所有角色中已确认的 `online` 数，单列尚待确认的数量。只有 `ready` 的执行节点进入显卡、内存和调度占用汇总。忙碌不影响就绪。
- `nodes` 和 TUI Nodes 列表分别展示 Presence 和 Resources。详情给出当前任期内最后一次活动时间和异常原因。宽度不足时压缩为一列，优先显示 `offline` 或 `unconfirmed`，其余执行节点显示就绪状态，其他角色显示 `online`。旧服务端缺少心跳字段时，已登记的节点显示 `unconfirmed`。
- `nodes --presence` 可与 `--readiness` 组合。为兼容原来的 `nodes -s`，`--state` 只匹配压缩列，不能与两个独立维度混用。`--json status` 的 `health` 以成员 ID 为键，`nodes` 和 `node` 的 JSON 在节点顶层返回 `presence`、可选的 `readiness` 和 `last_seen_at`（Unix 毫秒）。CLI 不用本机时钟推算在线状态。
- 硬件采样、调度计划峰值、过去一分钟的平均调度占用分别标注。缺失值用空列、横线或明确的未知状态，保留真实的零。模拟卡标明 simulated。GPU 从 0 编号，设备身份用 UUID，编号只作本次展示。

Viewer 可以筛选、查看状态和调度计划。当前客户端权限来自投票节点的状态响应，与列表中选中的设备权限相互独立。受限的操作给出只读提示。服务器对 Viewer 隐藏命令正文和外部链接路径，日志和产物需要 Operator。通过终端直接调用接口也需相同权限。Viewer 可维护本地模板。从网络 Job 生成可执行草稿或模板需要 Operator，避免把脱敏占位符保存为命令。暂时失联时保留上次快照并标明断线。收到明确的访问拒绝后清空网络快照，关闭旧命令结果，丢弃当时仍在途的命令回显并显示权限被拒绝。这不撤销已提交的操作。

`network recover` 和 `network revoke` 只能在独立 CLI 执行。TUI 仍可查看两项命令的帮助。`network recover` 遵循普通命令的历史规则，执行失败后也可以在本次会话中调出。恢复码从文件或标准输入读取，交互终端关闭回显。吊销由签发主机操作本地部署目录，不能从仪表盘所连网络推断签发目录。TUI 邀请投票节点时须带 `--trust-voter`，并在核对目标和全网控制权提示后输入 `trust`。

## 文案与 CLI 输出

默认英文。保留用户的名称、路径、描述与程序输出。提示简短、客观，省去无意义的称呼。文案应让人区分已发生的事实、填表要求和按键操作。

| 位置 | 推荐写法 | 表达的含义 |
| --- | --- | --- |
| 字段旁 | `Higher values take precedence.` | 字段如何影响调度 |
| 草稿注释 | `Job names should be unique among open jobs.` | 填写前需要知道的要求 |
| 输入框 | `Integer, min or max` | 这里可输入什么 |
| 页脚 | `Enter save   Esc back` | 现在能做什么 |
| 提交后 | `Requested pause for train` | 已接收请求，尚需确认执行结果 |

- 命令帮助来自同一份索引，`help COMMAND`、`COMMAND --help` 和 `:help COMMAND` 应一致。帮助无需连接 daemon。全局选项放在命令前，命令自己的筛选选项放在命令后。
- 默认报告按标题、数据、必要提示分组，数字右对齐，单位放在列标题或紧跟数值。整列无值时可省略。窄终端容不下表格时按记录换行，保留字段含义。
- 终端的 `jobs`、`nodes`、`template list`、`package list` 先连续列出记录，再把异常放入对应表下方的 `Diagnostics`。重复出现的包名还要带节点。任务诊断沿用列表的消歧短 ID，筛选后仍可关联。没有异常就省略这一节。
- `jobs`、`job`、`plan` 和 `check` 的逐节点原因分行显示，折行后对齐原因列。现有调度预览以字符串返回等待原因，客户端只在调度原因中识别计划内按序出现的节点前缀。普通失败信息保持原文。快照缺少完整任务历史，`plan` 在每组等待原因上方保留一次完整 ID。
- `status` 的资源与任务统计、`job` 的状态与资源要求、`node` 的节点信息与设置在宽度允许时左右并排。按实际显示列宽判断，两组信息放不下就上下排列。
- 操作回执优先在一行给出动作、对象和相关字段，过长则分行。提交成功给出带完整 ID 的查询命令，之后的设置和控制回执避免反复打印 ID。异步请求保留 `Requested` 和回执时的实际状态，不能提前宣告暂停、恢复或退出已经完成。
- 支持摘要的命令用 `--short` / `-s` 提供紧凑输出，`--shortstat` 给出计数。脚本读取 `--json`，不解析彩色表格。诊断写入标准错误。重定向、`NO_COLOR` 和 `TERM=dumb` 下的 CLI 报告不加颜色。原始日志和模板内容不加装饰。
- 错误写明失败原因，就近给出可操作的修正方式。提交失败保留草稿，允许继续编辑。请求结果未知时先查询，禁止根据超时自动换一个请求 ID 重发。

### CLI 自动化约定

- [静态预检](FILES_AND_ENVIRONMENT.md#静态预检的时间范围)只针对当前可达的资源。任一节点匹配返回 0。无匹配且无待确认的硬件信息返回 1，包括没有在线算力的完整快照。无匹配且仍有未知结果、输入无效或取不到报告时返回 2。完成的报告保留在 stdout，TUI 也保留逐节点原因。诊断走 stderr。
- `check` 重定向或用 `--json` 保留原节点到说明文字的映射。`--details` 选择含 `nodes` 的 JSON，节点有 `result`、`code`、`reason`，硬件通过后按输入别名提供 `inputs`。客户端不从旧服务的英文描述推断成功。
- `--json job JOB`、`--json status JOB` 和 `--json jobs` 共享当前观察到的 `state`、可选的 `node` 和 `reason`，保留历史 `attempts`。完整网络快照保持原格式。`job export` 与兼容命令 `fetch` 的 JSON 回执包含 `job_id` 和 `directory`。`package export` 列出 `package`、`node`、`digest` 和 `directory`。指定子目录时导出命令另列 `path`。各发布目标的状态见 Job 的 `publications`，规则见[产物交付](WORKLOADS.md#产物交付)。`logs` 保持原始字节，拒绝 `--json`。
- `--request-id` 只用于会记录请求回执的任务变更和节点策略变更。同 ID 不同参数应拒绝。对 `package pin` 等不能去重的命令显式传入该选项时，在操作前拒绝。
- `package list` 和 `package inspect` 可经 Entry 或投票节点查询。`package rm` 需要明确的 `--node`，受与 `package prune` 相同的保护。目标为投票节点时，显式 `--via` 必须与其一致。对 Worker 或 Entry 做本地包操作时，`--via` 指向投票节点，`--node` 指向副本所在节点。手动传输以 `--to` 指定目标，自动选择来源。`node gc NODE` 仅支持投票节点和 Worker。未指定可选目标时选择客户端配置的默认节点。`package prune` 和 `node gc` 默认为预览，`--dry-run` 与 `--apply` 互斥。`check` 和 `submit` 的两种独占范围互斥，单一选项仍可覆盖 TOML。

### 机器可读的命令错误

GDAC 报告能确认的事实，由用户、脚本或 Agent 决定下一步。普通终端沿用英文提示。指定 `--json` 时，CLI 将错误诊断作为一个 JSON 对象写到 stderr。

```json
{"error":{"code":"name_conflict","message":"Job name \"cqa\" is already in use."}}
```

- 只要求 `error.code` 和 `error.message`。程序按稳定的 `code` 分支，英文 `message` 供人阅读，措辞可以调整。按实际需要增加错误码。有额外事实时可提供 `error.details`，遵守调用者的可见范围。
- 请求已有去重 ID 时，用 `error.request_id` 原样返回。若写请求可能已经生效，但因断联无法确认，错误码应明确表示结果未知。不能仅凭超时断言提交失败或换新 ID 重发。
- [从 Worker 或 Entry 发布新版本](FILES_AND_ENVIRONMENT.md#非投票节点的文件管理授权)时，`package link` 和 `package import` 先展示节点、版本、字节数和完整清单摘要。CLI 和 TUI 均默认取消，按 `y` 才确认该摘要。脚本用 `--expected-digest HEX` 明确给出 64 位小写十六进制摘要。未确认时 `--json` 返回非零，stderr 的 `error.code` 为 `publication_confirmation_required`，`error.details` 含 `node`、`ref`、`size`、`digest`，stdout 留空。已知版本直接校验目录里锁定的摘要。
- 节点明确报告本地文件操作失败时，分别返回 `worker_storage_failed` 或 `entry_storage_failed`。无法确认结果时按 `result_unknown` 处理，先对账再决定是否重试。
- 保留现有退出码和 stdout 结果，包括 `check` 的无匹配报告和 `package verify` 的无效副本记录。成功查到任务正在排队时，等待原因属于查询结果。

错误码包括 `retired_syntax`、`name_conflict`、`request_id_conflict`、`forbidden`、`no_match`、`check_inconclusive`、`replica_invalid` 和 `result_unknown` 等。投票节点可通过 `X-GDAC-Error-Code` 传递具体原因。旧服务缺少该字段时按 HTTP 状态归类。写请求已发出但响应丢失时，不自动改投另一入口。

首版不提供重试策略、建议命令或完整的操作结果分类。请求回执查询与结构化调度诊断另议。

## TUI 布局与交互

- 默认沿用终端背景。颜色辅助表达焦点、状态和风险，去色后仍有文本和选中标记。避免依靠背景遮罩、动画或颜色传达唯一信息。
- 以终端显示列计算宽度。中文、组合字符、emoji 按完整字素处理，ANSI 样式不计宽度。表头与数值共用列定义。相同窗口下，状态、计数、提示和选中项长度变化不应推移相邻列、列表起点或页脚。保留末列避免自动折行。
- 列表页在表头上方保留完整分界线。Jobs 的筛选条件和近 24 小时统计独占一行，宽屏下统计与刷新间隔对齐。顶栏显示当前调度节点，调度权记录的修订号留给 CLI 诊断。
- 空列表在表头下说明原因，有可用操作时再提示一个按键，窄屏按句换行。区分尚无记录、当前范围为空和搜索或筛选无结果。根据权限提示新建任务，本地模板独立于网络权限。仅在选中行时显示对应菜单或预览的快捷键。
- 详情在宽屏靠右，窄屏可占用列表区域。操作、筛选、预览和命令面板只覆盖自身矩形，外围列表保留并继续更新。关闭后恢复原有焦点与滚动位置。内容过多用滚动或展开，保留返回键。小屏优先名称、状态、当前操作和返回方式。
- Jobs、Nodes 的普通详情中，大写 `J/K` 按字段下移或上移，跳过分组标题，视口跟随选中行。小写 `j/k` 切换记录。空格在原位展开或收起字段，`›` 标出选中行，`▾` 标出展开行。展开时固定字段名，`u/d` 逐行滚动，`PgUp/PgDn` 翻页，`Home/End` 跳到开头或末尾。移到相邻字段时收起原值。JSON 的 `J/K` 仍然逐行滚动。
- 刷新后按字段及其所属对象定位，重复字段区分 GPU、命令和分配对应的任务。字段消失时收起，切换记录后从头显示。任务的 Reason 和 Description 在 State 下方，未填写描述时显示 Not set。已关闭任务和只读用户也能展开多行描述。
- 在主界面按大写 `H` 或 `Shift+Tab` 切到上一页，按大写 `L` 或 `Tab` 切到下一页，首尾循环。各列表保留各自的选中项和滚动位置。弹窗和输入框优先处理按键。
- 方向键或 `hjkl` 导航，`l` 查看，`Enter` 进入操作或确认，`Esc` 退回一层。输入状态下普通字符用于录入。单行输入支持可见光标、左右移动、Home/End、删除和 Ctrl+U。筛选先改副本，Enter 应用，Esc 放弃。
- `:` 复用 CLI 和当前客户端目录、入口。支持引号与转义，不执行 shell 展开或管道。清楚区分隐藏运行中的命令与取消执行。命令历史仅驻留当前会话内存。
- 复杂编辑复用本机编辑器，依次读取 `GDAC_EDITOR`、`VISUAL`、`EDITOR`，最后使用 `vi`。编辑器使用私有临时文件，接管终端时恢复常规输入模式，退出后重绘。保存 Job 草稿先校验、预览，再明确提交。模板属于客户端，编辑模板不修改已提交的任务。
- 任务操作绑定完整 ID。刷新、排序、改名或筛选不能改变已打开操作的目标。不可执行的动作解释原因。危险操作确认时复核目标和执行状态。断线时明确标出快照可能过期。调度、权限、生命周期约束均由服务端最终裁定。

## 变更检查

1. 新增命令或字段时，检查帮助、示例、输入校验、默认值、读写、复制、JSON、历史记录及旧版本行为。保持没有该字段的用法可用。
2. 在 24×12、38×32、常用桌面宽度检查对齐、缩放、长文本和去色展示。使用模拟数据覆盖空列表、多卡、多节点、断线、缺失采样和旧记录。检查不可信文本不会向终端注入控制序列。
3. 以隔离的回环网络和伪终端验证 CLI 与 TUI 查询一致，测试编辑器交接、错误返回、确认和退出后的终端恢复。模拟结果与真实设备测试分开记录。
