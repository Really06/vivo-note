# vivo 原子笔记网页版：接口与资源分析

分析日期 2026-12-25，前端版本 7.2.1，编辑器包 `tinymce/202612011420`。这是非公开接口，随时可能变化。
标记：**[实测]** 对真实服务验证过；**[静态]** 只从前端代码得出，未调用验证。

## 1. 登录问题的原因与解决

| 入口域名 | 跳转的账号中心 | 结果 |
|---|---|---|
| `pc.vivo.com` | `passport.vivo.com`（海外版） | 已登录时 `/v3/web/login/authorize?client_id=131&…` 返回 302 到 `#/personalCenter`，不回跳套件 |
| `pc.vivo.com.cn` | `passport.vivo.com.cn`（国内版） | 正常回跳 `/suite` **[实测]** |

官网 JS 按 `location.hostname` 是否匹配 `vivo.com.cn` 选择账号中心。两边登录态独立，国内账号必须走 `.com.cn`：

```
https://passport.vivo.com.cn/#/login?client_id=131&redirect_uri=https%3A%2F%2Fpc.vivo.com.cn%2Fsuite
```

笔记页：`https://pc.vivo.com.cn/suite#/note`

## 2. 登录与鉴权 [实测]

- 基址 `https://pc.vivo.com.cn/note-api`，几乎全部为 `POST` + JSON。
- **只需要 `token` 和 `openId` 两个请求头，不需要 Cookie**。只带 Cookie 或只带 token 都返回 401。
  `source: 1`、`version`、`deviceId` 官方会带，但不是必需。
- 凭证来源：登录后在同源页面 `GET /note-api/account/getUserCookie`（带 Cookie），取
  `vivo_account_cookie_iqoo_openid` → `openId`，`vivo_account_cookie_iqoo_vivotoken` → `token`。
- 本地程序建议：内嵌 WebView 打开上面的登录链接 → 到达 `/suite` 后在页面内调用 `getUserCookie` → 存入系统凭据库（Windows 凭据管理器/DPAPI）。遇到 401 重新登录。cookie 有效期 14 天，再次访问不会延长 [实测]。

响应统一为 `{code, msg, data, ok}`：

| code | 含义 |
|---|---|
| 0 | 成功 |
| 401 | 未登录或失效 |
| 20000 | 参数缺失或格式错误 |
| 20405 | 方法不支持 |
| 23000 | 云空间不足 [静态] |
| 50000 | 同步冲突，`lastUpdateCount` 过期 |
| 50300 | 唯一键冲突（`data.type/uniqueKey`）[静态] |

## 3. 加密信封（`/v2` 接口）[实测]

请求体 `{"jvq_param": "<信封>"}`，响应 `{"jvq_response": "<信封>"}`。不带 `/v2` 的接口是明文 JSON。
实现见 [`research/lib/jvq.mjs`](../research/lib/jvq.mjs)，与官方模块交叉验证见 `research/tools/test_jvq.mjs`。

```
base64url(
  u16  2+8+len(header)
  u64  crc32(header)
  header: u16 协议=32 | u16 magic=203 | u16 keyVersion=1 | u8 encType=65
          u8 len | "com.android.notes" | iv[16] | u16 256 | RSA-2048 PKCS1v1.5(aesKey)
  AES-128-CBC/PKCS7(JSON)
)
```

AES 密钥与 IV 均为 16 位随机 `[0-9A-Z]`，由客户端生成；响应用**发起请求的同一组**密钥解密。线上响应实际是标准 base64（含 `+/=`），解码时两种字母表都要接受 [实测]。
待办模块（`subscribe.vivo.com.cn/todo/web`）用的是另一把公钥（模块 1057），不要混用；它还会覆盖 `window.VNoteServerMaodun`。

## 4. 同步模型

类似印象笔记的 USN 模型：账号有全局递增的 `updateCount`，每个对象有 `updateSequenceNum`。

- 写入时带 `lastUpdateCount`。实测传入过期值会被拒绝（50000）；网页端的做法是写之前先调 `getSyncState` 取最新值。
- `deleted`：**1 = 正常，0 = 回收站，-1 = 永久删除**（与直觉相反）。
- 删除接口里 `remove` = 移入回收站，**`delete` = 永久删除**。
- `guid` 由客户端生成，通常为 32 位无连字符 UUID；官方网页端生成的资源 guid 是 29–31 位小写字母数字 [实测]，不要按 32 位十六进制校验。
- 时间均为毫秒时间戳。

## 5. 笔记接口

🔒 = 加密信封

| 接口 | 参数 | 说明 |
|---|---|---|
| `/sync/getSyncState` | `{type:0}` | 返回 `updateCount`；网页端约每几秒轮询 [实测] |
| `/sync/getSyncChunk/v2` 🔒 | `{type:0, afterUsn, maxEntries, syncProtocolVersion:200}` | 增量拉取 noteBooks/notes/tags/resources 与 delete/remove；用 `chunkHighUsn` 翻页 [实测] |
| `/note/getAllNote/v2` 🔒 | `{maxEntries, pageNum, sortField, sortOrder, syncProtocolVersion:200}` | 列表，不含正文；`encryptType:1` 只取加密笔记 [实测] |
| `/note/getNoteForNoteBook` | 同上 + `{guid, isSeachEncryptNotes}` | 按笔记本；`guid:"0"` = 未分类 [实测] |
| `/note/getContent/v2` 🔒 | `{guid}` | `data` 直接是正文 HTML 字符串 [实测] |
| `/note/getIncludeItem/v2` 🔒 | `{guid, syncProtocolVersion:200}` | 单条元数据 + tags + resources [实测] |
| `/sync/combineSync/v2` 🔒 | `{type:0, lastUpdateCount, createSync?, updateSync?, deleteSync?}` | **编辑器保存用的主接口**，一次提交增改删 [实测] |
| `/sync/createSync/v2`、`/sync/updateSync/v2` 🔒 | `{type:0, lastUpdateCount, noteBooks, notes, tags, resources}` | 单独新建/更新 [实测] |
| `/note/update/v2` 🔒 | `{lastUpdateCount, syncUp:[{guid, noteBookGuid, attrUpdateTime}]}` | 移动笔记本等属性 [实测] |
| `/note/expunge` | `{lastUpdateCount, delete:[], remove:[guid]}` | 删除 [实测 remove] |
| `/service/recover` | `{type:0, lastUpdateCount, notes:[guid], documents:[]}` | 从回收站恢复 [实测] |
| `/service/getRecentlyDeleted/v2` 🔒 | `{type:0, beforeUsn, maxEntries}` | 回收站；首页传 `MAX_SAFE_INTEGER` [实测] |
| `/service/search/v2` 🔒 | `{keyword, words:[], syncProtocolVersion:100, batchSize, noteSort, documentSort}` | 搜索；`noteSearchAfter` 翻页 [实测首页] |
| `/tag/getAllTagNames`、`/note/getExistsType` | `{}` | 标签名、存在的附件类型 [实测] |
| `/statistics/note` | `{type:0, encryptType:null}` | 总数与各笔记本数量 [实测] |

排序 [实测]：`sortField` 0 = 修改时间，1 = 创建时间；`sortOrder` 1 = 降序，0 = 升序。置顶笔记始终在前。

**部分更新 [实测]**：`updateSync.notes[]` 只传 `guid` 和要改的字段即可，不传 `content` 时服务端保留原正文。

笔记主要字段：`guid, title, contentDigest(纯文本摘要), content, noteBookGuid("0"=未分类), createTime, updateTime, contentUpdateTime, attrUpdateTime, type(1=普通, 100=手写), encryptType, stickTop, stickTopTime, importantLevel, bgColor, paperTexture, pageMargins(JSON 字符串), alarmTime, symbolCnf, deleted`。
列表排序分页时：改正文要同时更新 `updateTime` 与 `contentUpdateTime`，改属性更新 `attrUpdateTime`。

### 笔记本

| 接口 | 参数 |
|---|---|
| `/noteBook/getList` [实测] | `{beforeUsn?, maxEntries}` |
| `/noteBook/create` [实测] | `{lastUpdateCount, syncUp:[{guid, name, createTime, updateTime, iconColor, parentGuid:"-1", sort}]}` |
| `/noteBook/update` [实测] | `{lastUpdateCount, syncUp:[{guid, name, updateTime}]}` |
| `/noteBook/checkExistByName` [实测] | `{name}` → `true/false` |
| `/noteBook/statisticEncryptAndNewFormat` [实测] | `{list:[guid], syncProtocolVersion:100}` |
| `/noteBook/expungeNoCascade` [实测，空笔记本] | `{lastUpdateCount, list:[guid], moveToGuid:"0"}` 删笔记本、保留笔记 |
| `/noteBook/expungeCascade` [静态] | `{lastUpdateCount, delete, remove, omitEncryptedNotes}` 连同笔记删除，**网页端把 guid 放在 `delete`，谨慎使用** |

笔记本命名 [实测]：`nameNew` 是显示名；`name` 是完整名，顶层与 `nameNew` 相同，子级为 `本名(祖先/…/本名)`。因此改名或移动时要连带更新所有子孙的 `name`。最多 3 级，名称最长 56 字 [静态]。
删除（官方“仅删除文件夹，保留笔记”）[静态]：`expungeNoCascade` 的 `list` 为该笔记本及全部子孙，`moveToGuid` 为其上级，顶层则为 `"0"`。

前端里的 `/noteBook/getTreeList` 线上返回 404，不要用。

### 历史版本

- `/history/note/list/v2` 🔒 `{noteGuid}` → `historyRecordList[]` [实测]
- `/history/note/detail/v2` 🔒 `{guid: 版本guid}` → 含 `content` [实测]
- `/history/note/report/v2` 🔒 上报版本，`{lastUpdateCount, deviceInfo, noteGuid, createList:[{guid, noteGuid, deleted:1, auid:"", title, content, contentDigest, contentMd5, versionTime, resourceGuids, resources, restoreTime:0}]}` [实测]
  - `contentMd5 = md5(title + content)`；`resourceGuids` 是全部附件，`resources` 只放录音（`category` 5）的完整信息，其中 `guid` 新生成、`resourceGuid` 为原附件。
  - 不改动笔记、不产生新序号；`lastUpdateCount` 过期也接受；回收站里的笔记也接受。`guid` 重复返回 50303。
  - **每条笔记只留 `versionTime` 最新的 10 个**，可以补报较早时间的版本。
  - 网页端在停止编辑 10 分钟后或离开笔记时上报，与最近一版 `contentMd5` 相同则跳过；打开笔记时若一版都没有，先补一版 [静态]。

## 6. 正文格式

正文是 HTML 方言，根节点直接是块元素，没有外层包裹。以下由官方编辑器命令实际生成 [实测]：

| 效果 | 标记 |
|---|---|
| 段落/对齐/缩进 | `<p style="text-align: center;">`，`<p indent="1">`（最多 5 级） |
| 标题 1–3 | `<p htype="h1"><strong><span style="font-size: 24px;">…`（h2=20px，h3=18px） |
| 加粗/斜体 | `<strong>`、`<em>` |
| 下划线/删除线/字号 | `<span style="text-decoration: underline;">`、`line-through`、`font-size: 20px` |
| 文字颜色 | `<span vcolor="red">`：black gray lightgray red orange yellow green blue darkblue |
| 高亮 | `<vnote-mark vcolor="yellow" type="1">`：red yellow blue green black [静态] |
| 列表 | `<ul><li>`、`<ol style="list-style-type: decimal;"><li>`（另有 lower-alpha） |
| 待办 | `<vnote-todo><todo-item done="false">…</todo-item></vnote-todo>` |
| 表格 | `<vnote-table filename="TABLE_yyyyMMdd_HHmmssSS_guid(资源guid)"><table-tr><table-td>…`；单元格只有纯文字，单行直接写，多行每行一个 `<p>`；没有合并、列宽、背景。上限 40 行 × 12 列、每格 200 字、每条 50 张 [静态+语料] |
| 分割线 | `<vnote-divider vcolor="black" type="line" size="1"></vnote-divider>`（line/dotted/smile/xxoo） |
| 图片 | `<vnote-image filename="IMG_20261225_202212400_guid(资源guid).png"></vnote-image>`；靠 `filename` = 资源 `name` 对应，真实笔记里都没有 guid 属性 [实测] |
| 录音 | `<vnote-audio duration="毫秒" filename="RECD_…_guid(资源guid)" name="显示名" index createdate type location>`；资源 name = filename + 扩展名（m4a/wav） [实测] |
| 录音转文字 | `<vnote-rt rinfo="录音filename,3,0,字数,起始秒">文字</vnote-rt>`；这类笔记 `type=9` [实测] |
| 其它 | `vnote-video`、`vnote-audio2`、`vnote-doc`、`vnote-audio`(录音)、`vnote-layout`、`vnote-symbol`、`vnote-font` [静态] |

编辑器内部用的是另一套 DOM（如 `vnote-todo` → `<dl data-vnote-tag>`），由插件互转；只有 `editor.getContent()` 的结果才能上传。
限制 [静态]：3 万字 / 10 万字符；图 70、表 50、视频/音频/文档/录音各 20；表格 40×12，单元格 200 字；单文件 200 MB；每条最多 2 个标签。

> **注意：官方编辑器会自动重存。** 打开旧笔记再切走，编辑器会重新序列化（`text-align:left;` → `text-align: left;`）并提交，正文没变但修改时间会变。
> 自研程序比较内容时应先归一化，没有实际改动就不要保存。遇到不认识的 `vnote-*` 标签必须原样保留，否则会丢数据。

## 7. 附件（vivo 云服务）[实测 64×64 PNG 小文件]

基址 `https://pc.vivo.com.cn/clouddisk-api`，请求头 `token`+`openId`，明文 JSON：

> 第 3 步必须带 `Origin: https://pc.vivo.com.cn`，否则返回 200 空响应且文件未保存 [实测]。

1. `POST /api/suite/web/meta/preUpload.do`：`{name, fileSize, checkSum:md5(文件), clientCreateTime, width, height, metaType(1图 2视频 3文本 99其它), mimeType, duration, rotate:0, source:"SKETCH", category:"NOTES", requestFrom:"SKETCH_NOTES", relateFlag:1, checkSumVersion:"2"}`
   → `metaId, uploadUrl, needUpload(false=秒传), needAsPart, partSize(8 MB), thumbnail.shouldCreate`
2. `POST /api/suite/web/meta/getStsToken.do` `{tokenType:1}` → `stsToken, stsRemaining`
3. `POST {uploadUrl}/api/file/webdisk/thumbUpload.do`（缩略图，可选）与 `/upload.do`：multipart 字段 `file`，请求头 `x-yun-ststoken / x-yun-openid / x-yun-metaid / x-yun-checksum / x-yun-checksumVersion: 2`
4. 大文件 [静态]：`rangeUpload.do`（另加 `x-yun-partidx`、`x-yun-length`）→ `confirmRangeUpload.do {metaId, fileCheckSum, checkSumList}`
5. 用 `combineSync` 同时提交资源（`createSync.resources`）和带 `<vnote-image>` 的正文。资源：
   `{guid, name, mime:"png", resourceKey:metaId, domainAddr:uploadUrl, resourceSize, resType:1, noteGuid, createTime, updateTime, fileID:metaId, deleted:1, sort, category}`
   新建表格的资源：`{guid, name: filename, mime:"table", resourceKey: guid, domainAddr:"table", resourceSize:0, resType:2, category:9, fileID:"table", clientType:"table", …}`，不需上传文件，与正文同一次提交。
   `category`：3 图片 4 涂鸦 5 录音 6 音频 7 视频 8 文档 9 表格（表格 `resType:2`、`resourceKey=guid`、`domainAddr:"table"`）

下载：原图 `{domainAddr}/api/file/webdisk/source/{metaId}?stsToken=…`，缩略图 `/thumb/{metaId}/w108h108?stsToken=…&openId=…`。

## 8. 未打通 / 未测试

- 导出 `/note/{type}/export/v2`：试过 word/pdf/markdown/txt 等均返回 20405；当前网页端的 Word 导出在浏览器本地生成。本地程序应自行导出。
- 加密笔记：正文读取和密码校验（`/password/encrypt/note/check`）未测试。
- 手写笔记（type 100）：内容是 zip 资源（`info.json` + webp 缩略图）[静态]，未测试。
- 永久删除、级联删除笔记本：有意未测试。
- 实时推送：网页端靠轮询 `getSyncState`，本地程序也可如此。
