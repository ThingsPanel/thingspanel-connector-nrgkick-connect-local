# P031 交付验收（2026-12-28）

- 查重：公开可见范围 PASS，任务精确限定旧代 Connect；无额外 Gen2 仓。
- 代码：固定双 GET，单外部 MAC 身份，响应身份/新鲜度/在线及状态门槛，不支持写，不接收厂商写密码，真实 SDK 生命周期和 MQTT；提交候选安装清单。
- 模拟：Go race/vet PASS、真实临时环回 Mosquitto wire PASS、SDK discovery/form/health/binding reconcile、设备 token 轮换、解绑及旧 generation 拒绝、两端失效不部分上报、13 个数据异常子用例（包括 0 和合法缺选项）、GET-only 安全、重定向/CIDR/凭据拒绝 PASS。
- Linux amd64/arm64 实际交叉编译成功。独立容器真实平台未验，后续官方 v1.4.10 CI 不能把部分成功当完成。
- 真机未测试。现场确认旧代型号/数据时间戳/字段出现形式及网关 read 权限后才可生产。不得销毁或替换其他已安装插件。
- 正式发布及资源中心提交审批未执行。没有 registry push、用户生产设备或写入/控制。
- 已准备独立官方 Linux 实际平台工作流（手动）见 ci/v1410/README.md；尚未真实跑完，不计平台通过。
