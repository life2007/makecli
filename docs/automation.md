# 使用命令配置采购订单通知

例如，采购订单创建且金额超过 10 万时，以采购系统要求的格式发送订单号。先用应用的实际对象、字段和已授权的接收地址替换示例值。若接收方需要的是全部标准事件，而不是由 Make 判断条件并组装请求，应配置事件订阅。

~~~yaml
key: purchase_alert
name: 大额采购订单提醒
type: Make.Automation
meta: {version: "1.0.0"}
properties:
  trigger:
    type: Make.Trigger.RecordCreated
    meta: {version: "1.0.0"}
    properties:
      entityKey: purchase_order
      condition: amount > 100000
  steps:
    - key: notify_purchasing
      type: Make.Action.HTTP.Request
      meta: {version: "1.0.0"}
      properties:
        method: POST
        url: https://purchasing.example.com/order-alerts
        body:
          orderNumber: "{{_trigger.record.orderNo}}"
~~~

以下命令中，`APP_ROLE` 是你选择的应用角色。凭据不写进文件；认证头使用完整 Secret 引用。

~~~sh
makecli automation validate -f purchase-alert.yaml --app purchasing --appRole "$APP_ROLE"
makecli automation create -f purchase-alert.yaml --app purchasing --appRole "$APP_ROLE"
makecli automation get purchase_alert --app purchasing --appRole "$APP_ROLE" > purchase-alert.json
~~~

新建规则默认停用。只改一个字段时，编辑上一步取回的完整定义，然后执行 `automation update purchase_alert -f purchase-alert.json`，使用相同的 App 参数。已启用的规则变更会立即生效；检查变更路径后加 `--confirm`。创建超时先按原 key 查询，不要换 key 再创建。

~~~sh
makecli automation enable purchase_alert --app purchasing --appRole "$APP_ROLE"
makecli automation run list --key purchase_alert --app purchasing --appRole "$APP_ROLE"
makecli automation run get "$RUN_ID" --app purchasing --appRole "$APP_ROLE"
makecli automation disable purchase_alert --app purchasing --appRole "$APP_ROLE"
~~~

校验通过不代表已执行。运行详情的 `recordReady=false` 表示记录尚未就绪；就绪后查看 Run 状态及各动作结果。停用只停止后续触发，不清空运行记录。
