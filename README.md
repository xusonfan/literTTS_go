# LibreTTS 本地版

基于 [LibreTTS](https://github.com/LibreSpark/LibreTTS) 的 Go 重构版。免费在线文本转语音（TTS）工具，通过逆向微软 Translator API 获取 Azure TTS 授权，无需注册、无需 API Key。

## 功能特点

- 🎯 支持 300+ 种语言和口音的 Azure TTS 声音
- 🔊 实时预览 + 音频下载
- ⚡ 长文本自动分段 + 并发请求加速
- 🎛️ 可调节语速和语调
- 📱 响应式 Web UI，支持移动端
- 📝 历史记录（最多 50 条）
- 🔌 支持添加自定义 API（OpenAI 格式 / Edge 格式）
- 🧹 可选 Markdown 语法剥离（朗读时自动去除格式标记）
- 🔒 可选密码保护

## 快速开始

### 直接运行（Go 二进制）

```bash
cd libretts
./libretts
# 监听 http://127.0.0.1:8080
```

指定端口和地址：

```bash
./libretts --port 8082 --addr 0.0.0.0
```

启用密码保护：

```bash
PASSWORD=mypwd ./libretts
```

### Docker 运行

```bash
docker build -t libretts:latest .
docker run -d --name libretts --restart unless-stopped -p 8082:8080 libretts:latest --addr 0.0.0.0 --port 8080
```

### Docker Compose

```yaml
services:
  libretts:
    build: .
    container_name: libretts
    restart: unless-stopped
    ports:
      - "8082:8080"
    command: ["--addr", "0.0.0.0", "--port", "8080"]
```

```bash
docker compose up -d
```

## API 参考

### 生成语音

```bash
# GET
curl -o output.mp3 'http://localhost:8080/api/tts?t=你好世界&v=zh-CN-XiaoxiaoNeural&r=0&p=0'

# POST
curl -o output.mp3 -X POST 'http://localhost:8080/api/tts' \
  -H 'Content-Type: application/json' \
  -d '{"text":"你好世界","voice":"zh-CN-XiaoxiaoNeural","rate":0,"pitch":0}'
```

#### 参数

| 参数 | 位置 | 类型 | 说明 | 默认值 |
|------|------|------|------|--------|
| `text` / `t` | POST body / GET query | string | 要合成的文本 | 必填 |
| `voice` / `v` | POST body / GET query | string | 声音名称 | `zh-CN-XiaoxiaoMultilingualNeural` |
| `rate` / `r` | POST body / GET query | int | 语速 (-100 ~ 100) | `0` |
| `pitch` / `p` | POST body / GET query | int | 语调 (-100 ~ 100) | `0` |
| `strip_md` | POST body / GET query | bool | 是否剥离 Markdown 语法 | `false` |
| `preview` | POST body | bool | 仅生成前 20 字（试听） | `false` |

### 获取声音列表

```bash
# 所有中文声音
curl 'http://localhost:8080/api/voices?l=zh&f=1'

# 完整列表
curl 'http://localhost:8080/api/voices'
```

#### 参数

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `l` | 按语言过滤（如 `zh`、`en`） | 全部 |
| `f` | 输出格式：`0`=TTS-Server 格式, `1`=ShortName→LocalName 映射, 空=完整 JSON | 完整 JSON |

## Markdown 剥离

勾选 Web UI 中的"去除 Markdown 语法"或 API 传入 `strip_md=true` 后，TTS 会自动剥离 Markdown 格式标记：

| Markdown | 朗读结果 |
|----------|----------|
| `# 标题` | 标题 |
| `**加粗**` | 加粗 |
| `[链接](url)` | 链接 |
| `![图片](url)` | （alt 文本） |
| `` `代码` `` | 代码 |
| `> 引用` | 引用 |
| `~~删除~~` | 删除 |
| `- 列表` | 列表 |

剥离流程：

```
Markdown 文本 → goldmark (CommonMark 解析器) → HTML → 文本提取
                                                        ↓
                                             正则兜底清理残留标记
                                                        ↓
                                             纯文本 → Azure TTS
```

## 长文本处理

文本超过 800 字符时会自动按句末边界分段，最多 3 个并发请求同时合成，完成后拼接为完整音频文件返回。

```
2640 字符文本
      ↓ splitText()
  段1(≤800) ──→ Azure TTS ──┐ (并发)
  段2(≤800) ──→ Azure TTS ──┤ (最多3个)
  段3(≤800) ──→ Azure TTS ──┤
  段4(≤800) ──→ Azure TTS ──┘
      ↓ 按序拼接
  完整 MP3 返回
```

## 架构说明

```
┌─────────────────────────────────────────────┐
│                Web UI (SPA)                  │
│  index.html + style.css + script.js         │
│  jQuery + Bootstrap + FontAwesome            │
└──────────────┬──────────────────────────────┘
               │ POST /api/tts
               ▼
┌─────────────────────────────────────────────┐
│           Go 后端 (main.go)                  │
│                                              │
│  refreshEndpoint()                           │
│    └─ HMAC-SHA256 签名                       │
│       → 微软 Translator API                  │
│       → 获取 Azure TTS 临时 JWT 令牌         │
│                                              │
│  构造 SSML → 并发请求 Azure TTS              │
│  拼接音频 → 返回 MP3                         │
└─────────────────────────────────────────────┘
```

### 文件结构

```
libretts/
├── main.go              # Go 后端（TTS 代理 + HTTP 路由）
├── go.mod / go.sum      # Go 依赖
├── Dockerfile           # 多阶段构建
├── docker-compose.yml   # Docker Compose
├── README.md            # 本文件
└── web/
    ├── index.html       # 前端页面
    ├── style.css        # 样式
    ├── script.js        # 前端逻辑
    └── speakers.json    # 预置声音列表（离线兜底）
```

### 内存占用

| 指标 | 数值 |
|------|------|
| 运行内存 (RSS) | ~5 MB（二进制）/ ~9 MB（Docker 容器）|
| 二进制体积 | 8 MB |
| Docker 镜像 | 19 MB（Alpine 基础镜像）|
| CPU 空闲 | ~0% |

## CasaOS 部署

1. 构建镜像：
   ```bash
   cd libretts && docker build -t libretts:latest .
   ```

2. CasaOS Web UI → **Apps → My Apps → Custom App**，粘贴：

   ```yaml
   services:
     libretts:
       image: libretts:latest
       container_name: libretts
       restart: unless-stopped
       network_mode: bridge
       ports:
         - "8083:8080"
       command: ["--addr", "0.0.0.0", "--port", "8080"]
   ```

3. 安装后访问 `http://<你的IP>:8083`

## 构建

```bash
# Go 二进制
go build -o libretts .

# Docker 镜像
docker build -t libretts:latest .
```

## 技术细节

- **语音来源**：Microsoft Azure Cognitive Services TTS（通过逆向认证），无需 Azure 订阅
- **认证方式**：HMAC-SHA256 签名，模拟微软 Translator Android 客户端获取临时令牌
- **Markdown 解析**：[goldmark](https://github.com/yuin/goldmark)（CommonMark 标准）+ 正则兜底
- **并发控制**：最多 3 个并发请求，信号量模式控制
- **音频拼接**：直接字节拼接（因 Azure 同参数下编码一致）
- **无外部依赖**（Go 二进制）：仅 `main.go` + 标准库 + goldmark + golang.org/x/net

## 许可证

基于 [LibreTTS](https://github.com/LibreSpark/LibreTTS) 原项目，遵循原项目许可证。