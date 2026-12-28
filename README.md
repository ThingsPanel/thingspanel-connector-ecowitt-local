# Ecowitt Local / 局域网气象连接器
免费 Apache-2.0 第一方代码，官方 Connector Kit service-go / SDK v1.1.0。实现 GW1100/GW2000/GW3000 的厂商 HTTP GET /get_livedata_info 只读子集。依赖真实部署支持此接口；未验证真机、正式安装和镜像发布。参考 [厂商协议](https://doctest.ecowitt.net/gw-http-api/live-data) 与 [厂商公开示例](https://www.ecowitt.com/shop/forum/forumDetails/496)。不用云或厂商账号；不写设备。
## 接入
管理员在隔离可信局域网部署，设置 ECOWITT_ALLOWED_IPS（逗号分隔实际授权私有 IP；测试允许 127.0.0.1），并配置独立租户运行实例/出口隔离，固定允许端口和地址。无公网、DNS、代理、重定向或任意路径，不在共享无隔离环境部署。启用 SDK 托管身份及 MQTT。填 base_url (http://192.168.1.10)、station_id (站点内唯一固定标识，关联物理设备，换设备必须修改)。仅固定 GET，查询每 10 秒一轮，多个绑定会重复查询，适用于少量通道。
发现户外及 ch_aisle 1..8 独立通道；以人工网关 ID + 通道稳定 hash，不证明硬件身份。单位明确才转换；温度 C/F→C、湿度 %、风速 m/s/km/h/mph→m/s、雨量 mm、雨速 mm/h。未识别值省略、不虚构零。observed_at 采集时间而非原始传感器测量时间。不支持其它模型、额外数组、下行、云、自动发现、传感器换位识别。通用 HTTP-poll 不支持按 ID 匹配数组的 metric pivot、混合单位和多通道动态发现；故独立插件。
## 测试及安装
go test ./...; go vet ./...; CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build .；ARM64 同理。启动需 CONNECTOR_SERVICE_IDENTIFIER=ecowitt-local CONNECTOR_INSTANCE_ID=demo。/health 与 SDK 表单；测试数据为合成 fixture。
Dockerfile 需实际 CI 构建两架构，镜像摘要与目录签名另行填写；模板目录示例中的 image_id 零值不是发布产物。正式安装参照官方 Kit publish-and-install。
