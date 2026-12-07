# watermark-enhance

用 CLI 控制三个本机水印服务。Go 主程序 `wmctl start` 启动三个独立的 Go 常驻进程。只有图片 CLI 和图片算法使用 Python。图片服务处理请求时按需启动 Python 算法子进程，文件和流转服务可独立于 Python 运行。

| CLI | 语言 | 当前状态 |
| --- | --- | --- |
| `wmctl` | Go | 启动、查询和停止全部或单个服务 |
| `wm-image` | Python | 调用 Go 图片服务，接入下方的参考图辅助算法 |
| `wm-file` | Go | 写入和核验文件来源编号 |
| `wm-flow` | Go | 每次发放追加记录，可从收到的副本核验链路 |
| `wm-crypto` | Go | 对短水印载荷加密和解密，兼容已有 `wm1.` 令牌 |

与操作系统交互的代码集中在 Go 的 `internal/platform`，现在负责进程分离和文件锁。专用内核驱动的接口待定。

## 在麒麟 Linux 上运行

文件、流转和总控需要 Go 1.25 以上，运行时无需 Python。以下是在银河麒麟 V10 SP1 环境下的命令。若 `go` 未加入 `PATH`，先运行 `export PATH="/usr/local/go/bin:$PATH"`。

```bash
go build -o bin/ ./cmd/...
export PATH="$PWD/bin:$PATH"
go test ./...
bash scripts/smoke-linux.sh
```

冒烟测试使用临时目录和密钥，验证原文件核验、二次传输、分支和进程退出。要保留水印副本供后续核验，使用受控保存的同一组密钥。下面的 `keygen` 只用于首次创建演示密钥。

```bash
export WATERMARK_CRYPTO_KEY="$(wm-crypto keygen)"
wmctl start file
wmctl start flow

printf '文件水印示例\n' > original.txt
wm-file embed --id delivery-001 original.txt issued.txt
wm-flow embed --from A --to B issued.txt delivered-B.txt
wm-flow embed --from B --to C delivered-B.txt delivered-C.txt
wm-file extract delivered-C.txt
wm-flow extract delivered-C.txt
wmctl stop
```

`wm-file extract` 核验来源编号。`wm-flow extract` 返回追踪编号和从第一跳到当前副本的节点、时间及事件编号。第一跳没有来源标记时需提供 `--id`，后续的 `--from` 需与上一跳接收方一致。B 也可以从 `delivered-B.txt` 另发给 D，两份副本各记录自己的分支。每份副本最多记录 32 跳，还受格式容量限制。提取退出码 0 表示核验通过，1 表示没有标记，2 表示输入、密钥、完整性或运行错误。

| 格式 | 标记位置 |
| --- | --- |
| PDF | 文档信息字典的自定义属性。已识别为签名或仅追加的 PDF 拒绝写入。 |
| DOCX、PPTX、XLSX | 保留内部文档内容，在 ZIP 包注释中保存标记。 |
| UTF-8 TXT | 在原始正文后追加不占显示宽度的 Unicode 标记。 |
| PNG、JPEG | 写入图片容器扩展字段，像素和原始图像压缩数据保持原样。 |

这些是**原文件标记**。另存、重压缩、过滤文本及截图可能移除标记。工具核验的是加密标记和当前副本携带的链路，无法证明文件正文从未被修改、节点名称对应真实身份、链路没有退回到一个旧的有效副本，或记录工具之外的转发。它也没有维护可集中查询的全局流转账本。Office 97–2003 二进制格式不在本轮范围内。

### 麒麟文件回归结果

2026-12-02 在银河麒麟桌面 V10 SP1、x86_64 上执行 33 组测试。每种格式使用一份专门生成的样本，Office 对照为 ZIP 重新打包，没有用 WPS 或 Microsoft Office 另存。

| 测试 | 麒麟实测 |
| --- | --- |
| 发放编号、A→B→C/D 两条分支、正文或像素检查 | 7 种格式均通过。PDF 用 Poppler 比较正文，Office 比较 ZIP 内各条目，PNG/JPEG 比较解码后的像素。 |
| 逐字节复制 | 7/7 仍可查来源和流转。 |
| 特定重写操作 | 7/7 丢失标记。操作分别是 Poppler 重新生成 PDF、移除 ZIP 注释的 Office 包重建、过滤 TXT 格式字符、ImageMagick 去掉元数据后重新保存 PNG/JPEG。 |
| 异常输入 | 错误密钥、发送方接不上、覆盖原件均被拒绝。TXT 样本的流转令牌篡改和调换顺序也被拒绝。 |
| 已知边界 | TXT 样本只保留一段有效旧链时仍可核验；测试中将完整标记移到另一份 TXT 正文后，链路仍能读出。系统未做正文绑定或防回滚。 |
| 链路容量 | 短编号 TXT 实测核验 32 跳，第 33 跳被拒绝。 |

复测脚本只使用合成文件和临时运行目录。Python 仅用于测试编排和制作样本，Go 服务运行时仍无需 Python。脚本还需要 Poppler 的 `pdftotext`、`pdftocairo` 和 ImageMagick 的 `convert`。

```bash
go build -o bin/ ./cmd/...
mkdir -p tmp
python3 scripts/test-carriers-linux.py --output tmp/carrier-test-results.json
```

`wm-crypto encrypt` 和 `wm-crypto decrypt` 通过标准输入和标准输出处理短载荷，并支持 `--context generic|image|file|flow`。加解密必须使用同一密钥和上下文。密文使用 Go 标准库的 AES-GCM 校验完整性。

服务在启动时继承环境变量。修改密钥后需重启服务。服务通过本机回环和独立访问令牌通信，默认在 `~/.watermark-enhance/run` 存放连接信息和日志。可通过 `WATERMARK_RUNTIME_DIR` 指定同一用户私有的目录。`wmctl` 和 `wm-crypto` 应在同一目录，或用 `WATERMARK_CRYPTO_CLI` 指定加解密程序。输出副本须使用新路径，保留原件。

## 局部拍屏隐式图片水印原型

要使用图片常驻服务，先安装 Python 3.11 以上和图片依赖，再用 `WATERMARK_PYTHON` 指向已安装 `wm-image` 的解释器。`wm-image embed --protect-id` 返回的 `candidate` 需保存到候选文件，供 `wm-image extract --candidates` 还原编号。

### Demo 1 演示范围

Demo 1 保留当前参考图辅助算法。演示者用原始 PNG 嵌入追踪编号，再从同一张加码图的手机照片提取。核验时提供无水印原图、同一密钥和这一张图的候选编号，证据不足时程序返回拒识。演示画面选一张有纹理的图片和一张有文字的白底文档截图。图片采用强度 `3`，白底文档演示先用强度 `4`，提取的最低相关分数 `0.08` 和最低候选分差 `0.035` 保持固定。强度 `4` 只用于已验证案例的演示，白底视觉效果还需做盲评。

先展示正面全图提取，再展示斜拍或只保留含文字区域的提取，最后移除候选里的正确编号，确认程序拒识。标题条可用于人工确认拍摄的版本，也可裁掉复验。正式读码使用画面像素。文件和流转水印的演示仍按前面的 `wm-file`、`wm-flow` 流程执行。

设备实拍结果、不同强度的限制和拍摄说明见 [Demo 1 实拍记录](FIELD_TEST.md#demo-1-实拍记录)。已验证的范围来自两种内容；纯白局部、无原图提取和跨设备稳定性还未通过验收。

### 普通页面接入

给图片常驻服务提供一张受控页面使用的原图和候选编号后，Go 主程序启动时自动调用图片算法，页面直接使用嵌过水印的像素。页面有查看原始尺寸和保存当前图像的操作，用普通浏览器窗口打开并按常规方式关闭。`wmctl start` 会启动服务但不抢占桌面。启用这一页只需要在启动图片服务前设置以下参数。更换原图或编号后重启图片服务。

```bash
export WATERMARK_PYTHON="$PWD/.venv/bin/python"
export IDV_PHOTO_WATERMARK_KEY="$(bin/wm-crypto keygen)"
export WATERMARK_PAGE_REFERENCE="$PWD/original.png"
export WATERMARK_PAGE_ID=demo-page-001
bin/wmctl start
xdg-open "$(bin/wmctl page)"
```

`wmctl page` 返回同机浏览器使用的临时地址，页面只读取这一张已嵌入的图片。取证时保留相同原图和密钥，把该编号写入候选文件后运行 `wm-image extract original.png screenshot.png --candidates candidates.txt`。要追踪保留的副本，请重用受控保存的密钥，不要每次启动都重新生成。

这个工具给静态图片嵌入低幅亮度水印，从照片或截图中判断它对应哪个发放编号。它独立于 IDV 和原有水印代码。输入是嵌入时使用的**无水印原图**、待识别图片、密钥，以及这一张原图曾发放的候选编号。程序在候选里查找完全匹配的编号，证据不足时拒识。目前需要原图和候选库，无法从一张未知照片中直接读出任意编号。

### 直接运行图片原型

使用 Python 3.11，在项目根目录执行。以下是 Windows PowerShell 示例。

```powershell
python -m venv tmp/photo-watermark-venv
$py = ".\tmp\photo-watermark-venv\Scripts\python.exe"
& $py -m pip install -r requirements.txt
$env:IDV_PHOTO_WATERMARK_KEY = & $py -c "import secrets; print(secrets.token_hex(32))"
& $py photo_watermark.py embed original.png marked.png --id delivery-001
@("delivery-001", "delivery-002") | Set-Content -Encoding utf8 candidates.txt
& $py photo_watermark.py identify original.png capture.jpg --candidates candidates.txt
```

把同一个 32 字节密钥保存在受控配置中，嵌入和提取都使用它。保留嵌入时解码得到的同一份无水印参考图。调整参考图尺寸、改变颜色或重新有损压缩会改变图案种子。参考图最小边长为 256 像素，输入按不透明 BGR 像素处理，透明通道和元数据不保留。输出使用 PNG。候选文件每行一个编号，最多 256 个不同编号。

提取默认用局部特征自动对齐，可以识别一部分看不见四角的样本。如果照片能看到原图的四角，而且内容太平滑无法自动配准，可额外传入 `--corners '[[118,122],[1022,94],[1045,740],[131,776]]'`，四点对应原图的左上、右上、右下、左下，坐标以待识别照片的像素为单位。相机照片中实际拍不到角点时无法使用此辅助方式。

输出 JSON 中 `source_id` 为识别到的编号，`reason` 为拒识原因，`visible_fraction` 为对齐后参与检测的参考图占比。退出码 0 表示识别，1 表示拒识，2 表示输入或运行错误。相关分数是度量值，尚未校准为概率。

## 麒麟 X11 桌面 Demo

在开启合成的麒麟 X11 图形会话中，`wmctl start` 可以让图片服务在应用窗口和桌面上显示低幅度水印。透明层只输出水印像素，点击和键盘输入仍由原来的应用接收。桌面水印随图片服务启停，按显示分辨率重新生成。此 Demo 支持当前 X11 屏幕，Wayland 会话需要另行适配。

先安装本项目的 Python 依赖。Go 构建还需要 C 编译器、`pkg-config` 和 X11、Xext、Xrender 的开发头文件，例如 Debian 系的 `libx11-dev`、`libxext-dev`、`libxrender-dev`。在该桌面用户的终端中运行：

```bash
CGO_ENABLED=1 go build -tags desktop_x11 -o bin/ ./cmd/...
export PYTHONPATH="$PWD${PYTHONPATH:+:$PYTHONPATH}"
export WATERMARK_DESKTOP_ID=kylin-desktop-demo-01
# 默认强度为 1。可按显示效果调整 WATERMARK_DESKTOP_STRENGTH。
# 从受控配置载入 IDV_PHOTO_WATERMARK_KEY，使用同一密钥做提取
bin/wmctl start
bin/wmctl status image
```

状态显示 `"desktop":"active"` 即已启动。`bin/wmctl stop image` 会移除水印层。已运行的图片服务需要重启才能启用水印或更换编号和强度。从 SSH 启动时需指定本用户当前图形会话的 `DISPLAY`，如环境所需，还要指定 `XAUTHORITY`。

把候选编号写入文本文件，每行一项。使用保持像素尺寸、包含完整桌面的截图进行提取：

```bash
wm-image desktop-extract screenshot.png --candidates candidates.txt --size 1918x878
```

把尺寸换成截图当时的桌面像素尺寸。手机拍屏可提供同一桌面布局的干净截图，使用 `--reference clean.png` 自动找特征对齐。照片完整拍到桌面四角时，也可传入 `--size` 和 `--corners`，角点按左上、右上、右下、左下输入。普通截图无需干净参考图。当前桌面 Demo 的实拍验证与之前的单页面实拍分开记录。

## 算法

1. 使用原图像素哈希、密钥和候选编号生成可重复的低频带限图案。图案分布在整个图面，平滑区降低振幅，有纹理处适度提高。
2. 使用 SIFT 局部特征和 RANSAC 估计照片与原图之间的平面透视变换。只在有匹配证据且照片实际覆盖的参考区采样，也可以提供参考图四角辅助对齐。
3. 对齐后比较亮度通带，在局部拟合原图亮度、模糊和微小位移的贡献，降低屏摄带来的内容干扰。将剩余信号和候选图案做加权相关比较。
4. 同时要求最高分和最高两项的分差达标。参考区域太小、几何匹配不足、分数低或候选接近时返回拒识。

该版本面向单张平面图片的发放归属，未建立来源库的自动原图检索、重复追加水印、匿名盲解码或对抗性防伪。它不跟踪拍摄人，也不会把相似分数当成来源凭证。

## 复跑

```powershell
& $py benchmark.py --examples tmp/photo-watermark-examples
```

合成测试使用固定种子、8 张 960×720 生成图、强度 3 和 32 个编号。每张图都测试正常截取和多位置裁剪。模拟拍照还加入透视、旋转、缩小、非均匀照明、颜色增益、伽马、失焦、噪声、周期条纹和 JPEG 压缩。条纹仅近似某些拍屏干扰。这里没有模拟手机的完整成像流程，也没有物理拍摄。

| 合成条件 | 正确编号 | 拒识 | 错误编号 |
| --- | ---: | ---: | ---: |
| 原尺寸，自动配准 | 7/8 | 1 | 0 |
| 中央或边角截图，未做拍照变换 | 12/16 | 4 | 0 |
| 小区域截图，原图面积约 5.5% | 1/8 | 7 | 0 |
| 轻度拍照，全图 | 14/16 | 2 | 0 |
| 中度拍照，全图 | 14/16 | 2 | 0 |
| 中度拍照，中央局部 | 12/16 | 4 | 0 |
| 中度拍照，边角局部 | 11/16 | 5 | 0 |
| 重度拍照，全图 | 12/16 | 4 | 0 |
| 重度拍照，中央局部 | 8/16 | 8 | 0 |
| 中度拍照，提供模拟器已知的四角 | 16/16 | 0 | 0 |
| 合计 | **107/144** | **37** | **0** |

55 个负对照全部拒识。样本共享 8 张源图，不能据此估计生产误报率。阳性样本的 37 次拒识都发生在配准或有效面积检查阶段，纯色图占 16 次，稀疏文字图占 11 次。默认强度下，8 张图的 PSNR 在 40.28–42.92 dB，单通道绝对改动的第 95 百分位为 3–5 个灰阶，最大 10 个灰阶。对照样例中平坦区仍能看出轻微纹理，强度 3 适合作为提取测试基准，主观隐蔽性仍需降低强度并结合实拍比较。

逐样本结果写入 [benchmark_results.json](benchmark_results.json)。每个阳性样本记为准确编号、拒识或错误编号之一。负对照包括无水印、错误密钥、编号库缺失和错误原图。带四角的这组模拟使用已知的几何坐标，因此它是辅助对齐的上限参考。实际标点误差还有待测量。

[实拍验证方案](FIELD_TEST.md)包含手机、屏幕、局部、斜拍和转发的采样方法，以及使用公开图像的留出模拟结果。照片验收仍需测屏幕像素结构、反光、真实摩尔纹、动态范围与手机图像处理。像素差和 PSNR 只能量化改动，隐式水印是否在平坦区或细文字周围能被肉眼看见，需要随机盲评。
