# 受限 Worker 上的 Python 进程通信

2027-01-01 · Beta 1 验收研究 · [Runtime 分工](RUNTIME.md#受限-linux-节点的目标行为) · [验证记录](../../DEVELOPMENT.md#python-ipc-and-pause-t91d)

**Beta 1 采用的范围。** Native 和 venv 优先使用 Bubblewrap。管理员显式允许后，受限节点可选择独立 UID 与 Landlock 运行 CPU Job。下文记录了研究时验证过的更强隔离条件。实际验收以 [Runtime 约定](RUNTIME.md#受限-linux-节点的目标行为) 为准，允许访问本机网络服务，要求保护其他 Job 的私有数据和通信端点。

本机虚拟机使用同一套 Python 命令验证了两种结果。能创建私有挂载时，`private-shm` 支持队列和进程池。不能创建时，`private-sockets` 支持私有套接字和管道，依赖 POSIX 信号量的用例按预期失败。两者都不直接开放宿主共享内存。用户可在 [setup](../../website/src/content/docs/guides/runtime-setup.md) 报告中查看 `unix_ipc`，不需要为 Job 声明 IPC 类型。

## 什么时候可以结束研究

建议用一份能复验的训练任务决定是否进入工程实现。判断时固定同一构建、同一组节点权限和同一套文件布局。不同环境各通过一项，只能说明这些环节可以分别实现。

| 要回答的问题 | 通过条件 | 目前的证据 |
| --- | --- | --- |
| 不给挂载权限，Python 还能使用进程池吗 | 两个低权限身份同时使用各自的临时目录、锁、队列和同名套接字，外部测试服务不可达 | [本地虚拟机](#没有挂载权限的对照)通过。需要预制目录和可信启动器切换根目录的权限 |
| 这套办法能支撑一次训练吗 | 在受限 Worker 上走 GDAC 实际派发，使用两个加载进程。与另一份任务重叠运行，读各自声明的输入。暂停、恢复的结果与连续运行一致，强停一份不影响另一份 | [训练对照](#用两个进程加载训练数据)在本机通过。尚未与上一行合在同一实现里 |
| 值得在租机上试吗 | 同一实现能提供解释器、依赖、只读输入、随机源、获配设备及所需的进程信息。缺少能力时在执行用户代码前拒绝，不扩大权限 | 仍缺少受限环境中的设备和进程文件视图 |
| 能对用户承诺支持吗 | 无卡和有卡实机依次通过。真实驱动、身份、网络、故障恢复和清理按[分阶段验收](BETA_1_REVIEW.md#分阶段验收)复验 | [租机 CPU 和单进程 CUDA 复测](../../DEVELOPMENT.md#autodl-retest-with-local-setup-and-one-gpu)分别通过。Python 通信仍只有本地结果 |

若同一条件下可重复出现失败，只增加一项能力就通过，而目标平台确实无法提供该能力或等效保证，可以停止这一条实现路线。记录所缺能力和启动前的拒绝依据。不要从单个失败推断所有平台或所有实现都不可行。

## 一个任务里有三种通信

训练程序可以同时用到三种机制。只跑一次 Python 或 CUDA 程序测不到这些行为。

| 谁在通信 | 例子 | 验收依据 |
| --- | --- | --- |
| 同一命令派生的进程 | Python 启动加载进程，取回样本 | 分别检查启动方法、队列、进程池。需要共享内存的程序还要实际读写共享内存 |
| 同一次执行中的独立命令 | `interrupt(pause)` 请求主命令保存进度 | 两边使用本次 Attempt 的 `tmp/` 交接请求和确认。其他任务不能连接 |
| 不同次执行 | `resume` 取回检查点 | 通过 `outputs/` 交接。上一次执行的套接字和临时文件不得带入新一次执行 |

现有 [Bubblewrap 启动代码](../../internal/runtime/session.go)为每条命令挂载私有的 `/dev/shm`。即使在相同 Attempt 内，也不能假定两个独立命令共享这块空间。需要相互通信时，可使用 `$GDAC_TMP` 下的文件或路径型 Unix 套接字。

## 哪一项限制导致了失败

本机 Linux、Landlock ABI 11、CPython 3.15.3。每组使用全新的 Bubblewrap 隔离目录，在里面给单独的测试进程施加 Landlock 限制。表中所有 `/dev/shm` 均为夹具私有的空 tmpfs。没有给测试程序开放主机共享目录。以下使用 `forkserver`，各行均重复了五次。

| 试验条件 | 启动子进程并用管道回传 | 创建锁和 SimpleQueue | Pool 计算并回传 | 创建并重新打开 SharedMemory |
| --- | --- | --- | --- | --- |
| 短路径，只有原临时文件权限 | 拒绝 | 拒绝 | 拒绝 | 拒绝 |
| 仅增补私有临时目录的 `MAKE_SOCK` | 通过 | 拒绝 | 拒绝 | 拒绝 |
| 只允许在私有 `/dev/shm` 读写、创建和删除普通文件 | 拒绝 | 通过 | 拒绝 | 拒绝 |
| 合并上两行的权限 | 通过 | 通过 | 通过 | 拒绝 |
| 另给私有 `/dev/shm` 增加 `TRUNCATE` | 通过 | 通过 | 通过 | 通过 |
| 同上，换成 103 字节的临时目录路径 | 路径过长 | 通过 | 路径过长 | 通过 |

切到 `fork` 或 `spawn`，管道测试在原权限下就能通过。它们的锁、队列和进程池仍然依赖信号量。只调整 Python 的启动方式无法让这些操作都成功。此处未运行 PyTorch 或实际训练。

### 路径长度

Linux [路径型 Unix 套接字](https://man7.org/linux/man-pages/man7/unix.7.html)的路径缓冲区有 108 字节。[CPython](https://github.com/python/cpython/blob/3.15/Lib/multiprocessing/util.py) 还会追加子目录名和文件名。本次实测中，ASCII 临时目录绝对路径为 75 字节时成功，76 字节时失败。短别名指向同一份 103 字节路径的目录也成功。这组数字只适用于本次解释器、命名方式和系统临时目录不可写的条件。

部署时应以实际绑定、连接和回传作为验收标准。优先建立由 Runtime 管理、每次执行独立的短路径，验证所有者和生命周期。别名试验没有验证持久化、竞态或重启后的清理。不能因此自动在公共目录创建可替换的映射。

### 套接字权限

在[同一 Landlock 域](https://man7.org/linux/man-pages/man7/landlock.7.html)内新建的服务端可供同域的客户端连接。主命令和 `interrupt` 即使 UID 相同也可能分别施加了限制。后端在本地虚拟机验证了三种情形。

- 同一个命令的子进程在短路径下有 `MAKE_SOCK` 就能启动 `forkserver`。
- 单独启动的 `interrupt` 要连接主命令时，还需要把 `RESOLVE_UNIX` 限定在本次 Attempt 的私有临时目录中。
- 两个不同 UID 的任务使用相同文件名时，各自可用。第二个任务连接第一个任务和测试用公共服务端的请求均被拒绝。

[Landlock 从 ABI 9 起](https://docs.kernel.org/userspace-api/landlock.html)提供路径型套接字的额外连接限制。后端在新内核上模拟 ABI 8 的权限集，发现 Unix 文件权限允许的公共套接字仍可连接。这是模拟结果。此前租机实测报告 ABI 8，尚未在该机复测这组通信。不能用独立 UID 或抽象套接字作用域推断路径型套接字也受同等保护。

### 锁和共享内存

CPython 的 [SemLock](https://github.com/python/cpython/blob/3.15/Modules/_multiprocessing/semaphore.c) 会使用 POSIX 信号量。Linux 上的[具名信号量](https://man7.org/linux/man-pages/man7/sem_overview.7.html)与 [POSIX 共享内存](https://man7.org/linux/man-pages/man7/shm_overview.7.html)通常通过 `/dev/shm` 访问。改变 `TMPDIR` 不会重定向这些对象。[IPC 命名空间](https://man7.org/linux/man-pages/man7/ipc_namespaces.7.html)覆盖 System V IPC 和 POSIX 消息队列，独立的挂载视图仍要另外提供。

虚拟机对照中，给每次执行单独的挂载视图和私有 `/dev/shm` 后，Native 与 venv 的队列和池都能使用。两个 Job 在自己的挂载中写入同名标记，首个任务的中断命令仍读到自己的值。这个结果依赖额外挂载能力，不能据此给 Job 开放宿主共享的 `/dev/shm`。仍须验证异常退出后的回收和资源上限。

## 没有挂载权限的对照

后端研究分支 `46ea1cd` 在隔离的 QEMU 虚拟机中预制了两份最小目录树。两个根目录中的 `/dev/shm` 是同一文件系统上的不同普通目录。可信准备进程没有 `CAP_SYS_ADMIN`，不创建挂载或命名空间。它持有切换根目录和身份的权限。去掉 `CAP_SYS_CHROOT` 后，切换根目录按预期返回 `EPERM`。

每个进程在启动 Python 前关闭多余描述符、切换根和工作目录、切换到独立 UID/GID、清空能力及附加组，再施加 Landlock。两个进程同时写入同名标记，观察者核对了不同的 inode 和属主。各自的 `forkserver` 和 `spawn` 都能通过套接字核对对端身份，使用 `SimpleQueue` 并从进程池取回 42。

这轮仍在 ABI 11 内核上使用 ABI 8 的权限集。两个身份切换根目录前都能连接合成的公共服务，切换后查找该路径得到 `ENOENT`。根目录内另一份公开可读的测试文件因 Landlock 返回 `EACCES`。这两项检查分别验证路径可见性和访问权限。[`chroot` 只改变路径解析](https://man7.org/linux/man-pages/man2/chroot.2.html)，不能单独提供隔离保证。

该虚拟机没有运行 GDAC 或 PyTorch。目录里预置了系统 Python、动态库和 `/dev/null`。尚未证明能在租机上按同样方式提供这些文件。尤其不能假定一个指向根目录外的绝对软链接还能访问原来的 Package。

## 用两个进程加载训练数据

在独立的本机夹具中，Bubblewrap 提供文件视图，Landlock 限制可访问的路径。CPython 3.13.17、PyTorch 2.11.0+cu130，只进行 CPU 运算，未挂载 GPU 或 `/proc`。让两个 [DataLoader](https://docs.pytorch.org/docs/stable/data.html) 子进程返回 16 个样本的平方与进程号，核对两个不同的子进程、样本顺序及总和 1240。

| 私有 `/dev/shm` 的权限 | 实际结果 |
| --- | --- |
| 不允许创建信号量 | 单进程通过。两个加载进程在创建队列的 `SemLock` 时失败 |
| 可读写、创建和删除普通文件，不能调整大小 | 队列创建成功。第一批张量无法调整共享存储大小，失败后目录中残留空文件 |
| 在上述私有目录增加 `TRUNCATE` | Btrfs 与 tmpfs 各自使用 `fork`、`spawn`、`forkserver`，每组重复三次，18 次全部通过 |

缺少 `/proc/cpuinfo` 时会打印 CPU 信息探测错误，本例结果仍然正确。完全移除设备文件后，`import torch` 就因缺少 `/dev/urandom` 失败。仅提供可读的随机源和私有共享目录，三个启动方式又都通过。这里仍由外层夹具提供设备路径，不能据此认定租机可以创建它们。

[T91f 的训练脚本](../../integration/testdata/torch_handoff/train.py)用两个加载进程读取 32 个合成样本，每批 4 个。主命令在第 16 个样本后等待请求，收到 `interrupt(pause)` 后将模型参数和已消费的样本编号写入检查点，再确认暂停。恢复时从新的临时目录接着训练，验证样本没有重放或遗漏。比较的是处理的样本数和模型参数的精确值，检查点文件本身无需逐字节相同。

复验时把脚本所在目录作为只读输入 `code`，选择已配好 PyTorch 的隔离 CPU 测试环境。在临时节点开启并发并提供两个 CPU Job 名额。分别提交三个独立 Job，设置 `finalize` 向 `outputs/complete` 追加一行 `done`。这项测试只用于手动验收，不给常规测试增加 PyTorch 依赖。

1. 连续运行使用 `python inputs/code/train.py reference`。
2. 另外两份 Job 的主命令、中断命令、恢复命令分别给同一脚本传入 `start`、`interrupt`、`resume`。两份都报告 `listening` 后强停其中一份。确认它的主进程和两个子进程退出、临时目录被清理、资源释放，没有检查点和收尾标记。
3. 核对幸存的三个进程身份。在脚本 25 秒的等待期内请求暂停，确认暂停和释放后再恢复。与连续运行组比较导出的 `result`，两份 `complete` 各有一行。

上述三组经本机 Native 和 Bubblewrap 实际派发，[执行记录](../../DEVELOPMENT.md#pytorch-worker-controls-t91f)包含并发对照。受限路径仍需通过相同的测试。此前[单卡 CUDA 对照](../../DEVELOPMENT.md#single-gpu-trial-with-exec-on-autodl)用到了特定进程的内存映射。下一步先验证能否同时提供私有共享目录、获准的设备和正确的 `/proc/self/maps`，再考虑投入完整的环境构建工作。

## 复验与接入条件

用 [T91d](DESIGN_REVIEW.md#验收计划) 验证现有 Bubblewrap 路径。单机回环部署、虚拟硬件，使用系统 Python 3。venv 子测需要 `uv`。用例通过 `package link` 引入合成脚本，启动 `forkserver` 工作进程，经过套接字确认暂停，再用 `spawn` 恢复，逐项核对导出结果。

```sh
UV_OFFLINE=1 go test -count=1 -v -run '^TestPythonHandoffT91d$' ./integration
UV_OFFLINE=1 GDAC_RACE_DAEMONS=1 go test -race -count=2 -run '^TestPythonHandoffT91d$' ./integration
```

用 [QEMU 夹具](../../integration/testdata/unix_lab/replay.sh) 复核 Unix 路径。当前脚本面向 Fedora x86-64，需可读的本机内核、CPython 3.15、uv、cpio、QEMU 和已缓存的 Go 依赖。以普通用户运行。三个场景各自启动一台临时虚拟机，不接入外部网络，不使用真实身份、磁盘或显卡。脚本会打印保留镜像与日志的临时目录。

```sh
bash integration/testdata/unix_lab/replay.sh limited private lifecycle
```

复验已打包的候选版本时，将 `GDAC_REPLAY_BIN` 设为已校验的 x86-64 便携包中 `bin/` 的绝对路径。脚本会逐字节核对复制进虚拟机的两个程序，仅用当前源码编译测试夹具。缺少任一程序会中止验收。

`limited` 与 `private` 分别验证缺少和具有挂载能力的情况。关键是子进程实际继承了哪些权限。受限组将降权与启动固定在同一 OS 线程。两组均核对测试子进程的 `CapBnd`、`CapEff` 与实际的 `unix_ipc`，任一条件不符就不能计为通过。`lifecycle` 复核发布前的执行与故障处理。虚拟机内的 CPU 验证不能替代真实驱动测试。

受限路径还要单独做反向测试。每项以新进程和新的测试目录运行，不接入生产网络。

1. 两个 Job 同时运行且使用不同身份与同名私有套接字，交叉连接必须失败。另验回环 TCP 服务可达。对外部文件系统套接字单列 ABI 与 Unix 权限，不把访问公开服务等同于读取其他 Job 的私有文件。
2. 用完整应用的启动方式测试数据加载，分别核对锁、队列、池和共享内存。所需的私有存储不可用时报告缺失能力。不得自动扩大权限、重跑命令或修改用户的 Python 配置。
3. 强停后检查后代退出与临时对象清理。执行证据不足时保持 Unknown，不复用旧身份或目录。
4. 对租机另验 CPU、GPU、驱动和跨机通信。自动选择实现前必须保留原有隔离承诺。没有满足条件的实现时，Runtime 报告不可用，无需新增 Job 配置。
