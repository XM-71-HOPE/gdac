# git-annex 能替 GDAC 做什么

这是[文件管理讨论稿](FILES_AND_ENVIRONMENT.md)的一次探索。建议先把 git-annex 作为文件传输和副本管理的候选工具。GDAC 保留包的版本、传输授权、就绪判定和任务占用记录。本文没有确定首版依赖。

## 从一个文件看清数据结构

以默认锁定模式下的 `datasets/cqa/train.bin` 为例。文件有 8 MiB，Git 主分支里对应的链接文本只有 204 字节。克隆后可以看见文件名，但链接目标可能还没有下载。

```mermaid
flowchart TD
    F["main 分支中的文件路径<br/>datasets/cqa/train.bin"] -->|"相对链接"| K["文件 Key<br/>SHA256E-s8388608--…bin"]
    K -->|"本机已有时"| D["本机 .git/annex/objects 中的内容"]
    K -->|"用 Key 查询"| L["git-annex 分支中的位置记录"]
    L --> A["Desktop 仓库 UUID"]
    L --> B["Server 仓库 UUID"]
    B -->|"派发前向目标节点复核"| V{"固定版本的全部文件可读且通过校验？"}
    V -->|是| Y["GDAC 可以登记该包就绪"]
    V -->|否| N["报告缺失或损坏，等待授权补齐"]
```

- **Git 主分支** 记录提交时的目录结构以及文件引用。包内文件改变后，可以保留新旧引用。只有仍有可用副本时才能取回旧内容。
- **文件 Key** 用于区分文件内容。本次使用的 SHA256E 还包含大小和扩展名。不同后端的 Key 规则可能不同。
- **git-annex 分支** 保存仓库 UUID、文件位置等信息。各仓库同步前的视图可能不同。UUID 标识一个仓库，不能直接当作 GDAC 的节点 ID。

参考 [git-annex 工作原理](https://git-annex.branchable.com/how_it_works/) 和[内部数据结构](https://git-annex.branchable.com/internals/)。

## 本机实验

在 Fedora 临时目录中解包并使用签名已验证的 git-annex 10.20261113，Git 2.56.1。用多个独立仓库模拟节点，样本是合成的 8 MiB 训练分片和 4 KiB 索引。没有访问真实训练数据或跨主机传输。以下按成功处理的文件数计量，未测网络流量。

| 实验 | 观测 |
|---|---|
| 克隆目录结构 | 目标可见两个文件名，本地内容为 0/2 |
| 授权补齐，再重复执行 | 首次复制 2 个文件，第二次普通拉取没有复制动作 |
| 仅更新索引，目标先列出缺失项 | 只复制索引，训练分片的 inode 和修改时间不变，旧索引仍可读取 |
| 目标释放训练分片，源节点未同步 | 源节点的 `whereis` 仍报告两份，目标能列出缺失的训练分片 |
| 在上述缺失状态运行普通 `fsck` | 命令成功。它允许本地只保留文件引用 |
| 指定一个只有元数据、没有实际内容的普通 Git 源仓库 | `copy --from=origin` 返回 0，目标仍缺 2/2 |
| 三套相同目录布局，分别放在不同路径 | 6 个文件入口复用了 2 份托管内容 |

最后几项关系到调度安全。[whereis 文档](https://git-annex.branchable.com/git-annex-whereis/)说明查询基于上次收到的记录。[copy 文档](https://git-annex.branchable.com/git-annex-copy/)也明确说明指定源缺少的文件会被跳过。因此，退出码和位置记录都不能单独证明整个包就绪。

## 外部文件夹能否原样登记

可以先把外部目录登记为 [directory special remote](https://git-annex.branchable.com/special_remotes/directory/)，启用 `importtree=yes`。实验使用只导入目录清单的模式，示意如下。这里假设已经初始化了单独的目录仓库。

```bash
git annex initremote Existing type=directory directory=/absolute/path/to/raw encryption=none importtree=yes
git annex import --no-content --from=Existing main
git ls-tree -r Existing/main
```

本次登记后，原件的 inode、权限、大小、修改时间及 SHA-256 均未改变，原目录没有新增文件。目录仓库没有持有这两个数据对象。显式从 Existing 复制到另一仓库后，目标两份内容都通过校验。通过第三个仓库在两个远端之间复制可能需要中间暂存，不能假设没有额外磁盘开销。

**必须区分两种 import。** 旧式 `git annex import <路径>` 默认会移走源文件，不能用来实现 `gdac package link`。本次使用的是带 `--from` 的特殊远端方式。[官方 import 文档](https://git-annex.branchable.com/git-annex-import/)

外部索引正常修改后，重新导入只报告索引变化。再改一个字节并恢复原修改时间、保持大小不变，重新导入未发现变化。强制按文件内容计算 Key 发现不匹配，按旧 Key 取回时校验失败。这说明外部目录登记只提供某一时刻的记录。若仍允许外部写入，即使开跑前校验也无法冻结训练期间的内容。

## 包身份需要独立于仓库布局

实验将相同的两个文件放在同一仓库的三处。默认锁定模式下的链接指向仓库根目录下的对象库，路径深度改变会改变链接文本。

| 包根目录 | 链接前缀 | Git 子树 ID 前缀 | 规范化清单摘要前缀 |
|---|---|---|---|
| `cqa/` | `../.git/annex/` | `e072aca6` | `f75182bb` |
| `datasets/cqa/` | `../../.git/annex/` | `926fb6ce` | `f75182bb` |
| `datasets/othername/` | `../../.git/annex/` | `926fb6ce` | `f75182bb` |

本次用包内相对路径和文件 Key 组成有序列表，序列化为紧凑 JSON 后计算 SHA-256。实验只覆盖普通文件和同一 Key 后端。正式格式还需约定可执行位、空目录、链接和路径编码。若将来支持多种后端，可直接规范化为包内路径、大小和原始内容摘要。保留 Git 提交与目录路径用于找回清单，任务固定不可变的包身份。

## 给 GDAC 的最小接口

1. 发布包版本时确定清单。检查指定版本下所有预期路径，防止未纳入 annex 的普通文件被遗漏。Job 提交时可保留版本范围，按[现行选择规则](FILES_AND_ENVIRONMENT.md#job-如何选择文件)在首次派发时锁定清单。
2. 目标节点报告缺失内容。可用 [git annex find](https://git-annex.branchable.com/git-annex-find/) 的 `--branch=<commit> --not --in=here --json` 枚举缺失的 annex 文件。只做预检时到此为止。
3. 用户已明确授权传输时，从许可范围内的源补齐缺失 Key。重复请求且目标已完整时，不发起复制。
4. 目标按原清单重新核对路径、可读性及内容。全部通过后一次发布整个包，执行期间保护所用版本。任一项缺失或损坏都要给出具体文件和原因。

本机验证覆盖了查缺、复制和校验。尚未验证断网、多机并发、掉电后的恢复、租用节点权限隔离或大规模数据集上的性能。包的原子发布和运行期间的占用保护仍属于 GDAC 的设计工作。
