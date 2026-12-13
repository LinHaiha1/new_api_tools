# 首页单模型监控

在 Tools 的「模型状态监控 → 公开监控」中填写公开名称、令牌分组和模型 ID，勾选允许访客查看。默认不公开。保存后可在 `/compact.html` 预览。

服务状态统计所选分组和模型的 New API 日志，未调用的格子默认绿色。只有该组合仅路由到一个渠道时，统计才代表单一渠道。两排共用 24 个 15 分钟区间，最右侧是当前区间。仅公开展示名称、状态、时间和检测频率，不返回调用次数。

## 定时答题检测

「模型思考等级」默认使用 `low`，可选 `medium`、`high`、`xhigh`、`max`。保存后下一次定时检测将以 `reasoning_effort` 传递选项。切换等级保留历史记录，普通用户请求不受影响。请按上游模型支持的等级选择。

在「公开监控」中选择 Docker 内网地址，填写所选分组的专用限额令牌、题目和标准答案。默认题目是糖果题，答案为 21。自定义题目应指定简短明确的输出格式，例如“仅回答数字”。改分组时同时核对令牌所属分组。

已存令牌仅返回遮罩，留空保留原令牌。工具会把在页面录入的令牌明文保存在 `DATA_DIR/model_monitor/state.json`。限制对挂载目录及备份的访问，公网管理页面使用 HTTPS。不要在题目、公开名称或地址中填写令牌。清空令牌不会吊销上游令牌。

允许的地址由 Tools 的服务端环境限定，多个地址用英文逗号分隔，首项为默认值。更改允许列表后需要重建 Tools 容器。仅修改列表内的选择、令牌、题目或答案可在管理页面保存生效。旧版环境变量 `MODEL_MONITOR_API_KEY` 仅供首个地址使用。

```dotenv
MODEL_MONITOR_BASE_URL=http://new-api:3000/v1
MODEL_MONITOR_API_KEY=
```

地址示例适用于共享 Docker 网络且 New API 服务名为 new-api 的情况。仅在公开监控和定时检测均启用且已配置凭据时，服务端向 `/v1/chat/completions` 发送题目。每 15 分钟一次约为每天 96 次付费请求。刷新网页不会触发检测。灰色表示没有有效答题结果，绿色表示答对，黄色表示答错。默认使用容器的 `/app/data` 挂载。

## 嵌入 Classic 自定义首页

在 New API 域名对应的 Nginx server 中只转发下面两个路径。示例假设 Nginx 在宿主机运行，Tools 只监听宿主机的 1145 端口。容器内的 Nginx 应改为实际可访问的 Tools 地址。保留 Tools 的 SAMEORIGIN 限制。无需开放 Tools 后台、旧版 embed 接口或其他 API。

```nginx
location = /model-monitor/compact.html {
    proxy_pass http://127.0.0.1:1145/compact.html;
    proxy_set_header Cookie "";
    proxy_set_header Authorization "";
}
location = /model-monitor/api/public/model-monitor {
    proxy_pass http://127.0.0.1:1145/api/public/model-monitor;
    proxy_set_header Cookie "";
    proxy_set_header Authorization "";
    proxy_read_timeout 8s;
}
```

在「系统设置 → 其他设置 → 首页内容」中保留原 HTML，在 Base URL 卡片前插入以下片段。深色页面可在地址末尾加 `?theme=dark`。

```html
<iframe title="模型状态与降智检测" src="/model-monitor/compact.html" referrerpolicy="no-referrer" style="display:block;width:100%;height:107px;box-sizing:border-box;background:var(--tr-card-inner,#f8fafc);border:1px solid var(--tr-border,#e2e8f0);border-radius:14px;margin-bottom:12px;"></iframe>
```
