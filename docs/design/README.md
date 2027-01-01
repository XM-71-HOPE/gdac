# GDAC 设计文档

从[系统设计总览](DESIGN.md)开始，了解设备如何加入网络、任务如何派发，以及节点掉线后如何恢复。

要运行 GDAC，请看[使用说明](../../README.md)。要确认某个设计已经实现和验证到哪一步，请看[开发与验证记录](../../DEVELOPMENT.md)。

## 按主题查找

| 想了解的问题 | 设计文档 |
| --- | --- |
| 预处理、只读环境、提前准备、回收和产物交付 | [从预处理到训练](WORKLOADS.md) |
| 为什么直接用 `submit`，如何区分 `--via` 和 `--node`？ | [命令分层与节点选择](TERMINAL.md#命令分层与节点选择) |
| 脚本如何识别命令错误与结果未知的写请求？ | [机器可读的命令错误](TERMINAL.md#机器可读的命令错误) |
| 界面如何对齐、交互和提示怎样保持一致？ | [CLI 与 TUI 设计约定](TERMINAL.md) |
| 哪些节点能接任务、投票或接管调度？ | [节点角色](DESIGN.md#设备接入与资源登记) · [权限和信任](DESIGN.md#身份与信任边界) · [服务器同步](DESIGN.md#服务器同步) |
| 节点地址由谁提供，换 IP 后如何连接？ | [通信地址与连通性](DESIGN.md#通信地址与连通性) |
| 任务如何匹配设备、选择多张 GPU 和排队？ | [调度器与多卡分配](SCHEDULER.md) |
| 多层抢占如何计算资源承诺、决定恢复顺序？ | [嵌套抢占与严格恢复](PREEMPTION.md) |
| 依赖何时满足？暂停、取消和收尾命令如何交互？ | [任务依赖与生命周期](TASK_DEPENDENCIES.md) |
| 数据集、代码和运行环境如何选版本、传输和清理？ | [文件管理与运行环境](FILES_AND_ENVIRONMENT.md) |
| 节点允许登记哪些目录？撤销授权影响哪些副本？ | [Package Roots](FILES_AND_ENVIRONMENT.md#package-roots) · [清单大小](FILES_AND_ENVIRONMENT.md#清单大小) |
| 租用节点如何选择执行方式，谁能刷新检测结果？ | [本机授权与信任边界](RUNTIME.md#受限-linux-节点的目标行为) · [本机操作](TERMINAL.md#runtime-的本机操作) |
| 谁负责启动进程、核实退出和故障对账？ | [Runtime 接口草案](RUNTIME.md) |
| 各进程如何分工，执行许可如何持久化？ | [工程设计与技术选型草案](ENGINEERING.md) |

## 评审与验收

- [Beta 1 汇总与租机隔离评审](BETA_1_REVIEW.md)区分版本改进、独立原型和真实迁移的前提。
- [受限 Worker 上的 Python 进程通信](RUNTIME_IPC.md)记录套接字、锁、进程池、暂停与跨任务隔离的对照实验。
- [系统设计评审](DESIGN_REVIEW.md)记录设计取舍。[验收计划](DESIGN_REVIEW.md#验收计划)列出测试场景、编号和预期结果。
- [设计一致性复审](CONSISTENCY_REVIEW.md)检查跨模块的边界条件和故障场景。
- [git-annex 调研](GIT_ANNEX_REVIEW.md)记录包管理方案的实验与评估。

评审中的早期提案与已确认的行为有出入时，以[系统设计总览](DESIGN.md)和对应模块的设计为准。
