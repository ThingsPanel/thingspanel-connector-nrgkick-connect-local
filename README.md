# NRGkick Connect 本地旧代充电监测 · TP-819-v2 P031

免费基础只读连接器，ThingsPanel Connector Kit service-go / SDK v1.1.0。仅面向 **2022/23 前旧代 NRGkick Connect 网关 + 蓝牙充电单元**，使用厂家 2019 JSON WEB API 的两个只读 GET。不适用于 NRGkick Gen2（收费项目）、Modbus 或蓝牙直连。**不发送控制命令，不启停、不调电流、不做光伏调度。**

### 数据采集方式

实时功率、累计能量、相电流在 measurements；充电状态、网关/设备连接在 settings。两个端点需按已授权充电单元蓝牙 MAC 读取，确认两响应都指向相同设备、在线且时间有效，再作为一批遥测上报。采用固定的配对读取方式，确保同一设备身份和采样组；任一路失败均不拼接旧数据。

## 配置与边界

正式签名目录按需安装；运营方须明确填写 `NRGKICK_ALLOWED_CIDRS`，仅允许获授权的设备/API 目标 CIDR，无默认值，禁止 IPv4/IPv6 `/0`、管理及云元数据网段。正式镜像以非 root（UID:GID 65534:65534）运行，绑定状态每 10 秒同步，与设备采集周期独立。

1. 运营方先确认硬件是旧代 Connect 网关，使用厂商授权 LAN；从本地网关获知准确蓝牙充电单元 MAC（不是 Connect Wi-Fi MAC）。不进行网段/蓝牙扫描。`device-connector.yaml` 与 `plugin-catalog-entry.example.json` 为配置示例；正式安装使用对应签名目录和架构。
2. 安装服务接入插件后，填 [示例](examples/legacy-voucher.json) 的 `nrgkick_config` JSON，替换保留文档地址与人工确认的 MAC。gateway_url 仅 HTTP(S) origin；禁止路径、query、凭据、URL userinfo。蓝牙 MAC 使用六个冒号分隔的十六进制字节，大小写规范化。外部发现号仅由该 MAC 稳定计算，protocol_config 同时返回 remote_id 与精确外部 device_number；v1.4.10 平台后端 svc-* 不覆盖原始号。
3. 旧厂商 API 读取不使用密码；原 TP-819-v2 来源中的 password 用于写设置，**本只读基线不要求、不存储、不传送充电密码**。若目标固件实际需认证，请停用并提供厂商正式说明，不绕过。平台运行 identity、设备 MQTT token 由 SDK 分别使用；网络访问限定运营方批准的 `NRGKICK_ALLOWED_CIDRS` 精确 /32 或专用设备网段。托管无 allowlist 拒绝运行，HTTPS 标准证书校验，HTTP 限隔离 LAN；禁止将管理网络/云元数据等加入允许范围。
4. 配置 interval_seconds 默认15（5..86400s）、timeout_seconds 默认10（2..30s，含两次请求）、max_age_seconds 默认180（30..1800s，在目标固件实际刷新周期基础上选）。发现仅已配置 MAC；按固定 GET /api/measurements/<BT MAC> 与 /api/settings/<BT MAC>，间隔 300ms，不在旧网关高频交错。HTTP 204/非 200、Message 非空、缺字段/MAC 不匹配、Online false、Info.Connected false、时间陈旧/明显未来等均视异常：只报告离线，不发布正常遥测或缓存拼接。成功下一轮自动恢复；SDK 重连、凭据轮换与解绑遵守 generation 隔离。禁止写方法。

## 字段（只读）

- power_w：ChargingPower kW ×1000；total_energy_kwh：ChargingEnergyOverAll kWh；current_l1_a/current_l2_a/current_l3_a：三相电流 A，必须完整 3 元素；charging：Values.ChargingStatus.Charging 原始布尔值（不把 false 当离线）。
- 可选可用数据：power_l1_w/l2/l3（各相 kW ×1000）、voltage_l1_v/l2/l3（V）、frequency_hz、temperature_c。缺失的可选字段不编造，明确错误格式不接受，原值 0 保留。
- observed_at：设备 measurements.Timestamp Unix 秒（UTC），不是任意当前时间。要求两个响应时间有效，允许有限网关时间差。ChargingEnergy（最近会话）在历史实现中可能指向已终止会话，不作为可靠当前会话计数；不宣称车已连接或正在充电之外的状态。

## 开发与参考

```sh
go test -race -v ./...
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /tmp/nrgkick-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/nrgkick-arm64 .
```

开发测试使用环回模拟环境；现场按设备固件核对身份、时钟、权限、数据方向及网络配置。来源、许可证和阶段见 [docs/sources.md](docs/sources.md)、[docs/acceptance.md](docs/acceptance.md)、[LICENSE_SCOPE.md](LICENSE_SCOPE.md)。正式安装请从签名目录选择对应版本。
