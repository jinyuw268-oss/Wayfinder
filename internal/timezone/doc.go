// Package timezone 面板实际生效的时区:面板设置里的时区(Panel.TimeZone),留空或本机没有该时区数据时为系统时区。
//
// 规则集与订阅的每天定点更新按同样的规则取时区(routing 的 panelLocation、subscription 的 loadLocation);
// 面板元信息接口 EpMeta(实现在 httpserver)与诊断导出(backup)给出这里算出的名字(model.PanelMeta.TimeZone),
// 界面上的时间按它显示,与定时任务一致。
//
// 系统时区的名字:OpenWrt 上 init 脚本把系统时区(uci 的 zonename)作为 TZ 交给面板,time.Local 的名字就是它,没有
// 时区设置时为 "UTC";没有 TZ 而读了 /etc/localtime 时,取该文件(通常是指向时区数据的链接)在 zoneinfo/ 之后的路径。
// 推不出名字时为空,界面这时按浏览器所在设备的时区显示。
//
// 本包不挂接口、不登记服务;测试只用 httptest 的随机端口,不用测试端口段与网络命名空间。
package timezone
