# Ecowitt Local / 局域网气象连接器
免费 Apache-2.0 第一方代码，官方 Connector Kit service-go / SDK v1.1.0。实现 GW1100/GW2000/GW3000 的厂商 HTTP GET /get_livedata_info 只读子集。依赖真实部署支持此接口；未验证真机、正式安装和镜像发布。参考 [厂商协议](https://doctest.ecowitt.net/gw-http-api/live-data) 与 [厂商公开示例](https://www.ecowitt.com/shop/forum/forumDetails/496)。不用云或厂商账号；不写设备。
## 接入
管理员在隔离可信局域网部署，设置 ECOWITT_ALLOWED_IPS（逗号分隔实际授权私有 IP；测试允许 127.0.0.1），并配置独立租户运行实例/出口隔离，固定允许端口和地址。无公网、DNS、代理、重定向或任意路径，不在共享无隔离环境部署。启用 SDK 托管身份及 MQTT。填 base_url (http://192.168.1.10)、station_id (站点内唯一固定标识，关联物理设备，换设备必须修改)。只使用固定 GET。发现与遥测共用同一网关、至少60秒间隔的快照，多个绑定不会触发额外请求；失败亦限频，不返回旧数据冒充成功。每个绑定只上报同一成功快照一次，保留原采集时间。请勿让多个运行实例/其它客户端同时高频查询同一网关。
发现户外及 ch_aisle 1..8 独立通道；以人工网关 ID + 通道稳定 hash，不证明硬件身份。单位明确才转换；温度 C/F→C、湿度 %、风速 m/s/km/h/mph→m/s、雨量 mm/in→mm，雨速 mm/h、in/h→mm/h。翻斗与压电雨量分开字段、不求和；wh25 单一室内探头温湿度/绝对与相对气压（hPa/inHg→hPa）单独发现，多个无明确身份的 wh25 不自动合并。未识别值省略、不虚构零。observed_at 采集时间而非原始传感器测量时间。不支持其它模型、额外数组、下行、云、自动发现、传感器换位识别。通用 HTTP-poll 不支持按 ID 匹配数组的 metric pivot、混合单位和多通道动态发现；故独立插件。
## 测试及安装
go test ./...; go vet ./...; CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build .；ARM64 同理。启动需 CONNECTOR_SERVICE_IDENTIFIER=ecowitt-local CONNECTOR_INSTANCE_ID=demo。/health 与 SDK 表单；测试数据为合成 fixture。
Dockerfile 需实际 CI 构建两架构，镜像摘要与目录签名另行填写；模板目录示例中的 image_id 零值不是发布产物。正式安装参照官方 Kit publish-and-install。


## 1.0.1 候选评审注意事项

厂商 [Live Data 指南](https://doctest.ecowitt.net/gw-http-api/live-data) 提醒同一网关
查询间隔不得短于 60 秒；整个响应包含所有传感器。这次评审修改仅针对已知读数、
采集频率与重复上报问题。旧版 outdoor/ch-1..8 设备编号及翻斗雨量字段保留，
压电雨量为 `piezo_daily_rain_mm` / `piezo_rain_rate_mm_h`，室内新编号为
同一 station_id 下的 `/indoor`，没有实际读数的设备不构造。所有其它数组仍不支持。
不提供下行写入。合成 fixture 不是硬件验收。
正式安装仍需维护人员签名目录、每次安装明示 IP allowlist、每租户独立网络隔离，
不要向公共目录写入客户 IP，不得通过共享无隔离实例缩减步骤。

## 1.0.1 候选实际 Agent 安装复核（2027-01-01）
[AMD64/ARM64 双原生隔离验收](https://github.com/ThingsPanel/thingspanel-connector-ecowitt-local/actions/runs/53032609696) 全部成功。v121 官方 Agent 校验真实二进制和候选归档，但使用独立临时实验签名；实际候选容器非 root、只读、无挂载。模拟10个独立身份（户外、8个通道、1个室内）真实发现、温度及分离雨量单位转换、60秒内同一次请求和原观察时间、拒绝未授权IP/端口、故障不返回旧值、失败限频及恢复同一身份/新时间、撤销停机均通过。未验真实网关及生产隔离、正式签名；不要在共享无隔离实例部署。版本升级应使用原插件ID，不创建重复条目。
