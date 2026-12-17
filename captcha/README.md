# captcha

生成图形点选验证码：用户按照顺序图中的提示，依次点击主图中的图形，服务端再校验点击坐标。

```go
import (
    "encoding/base64"
    "time"

    "github.com/opentoys/pkg/captcha"
)

store := captcha.NewStore(5 * time.Minute) // 内存存储，过期时间为 5 分钟
c := captcha.New(nil, store)              // nil 背景使用纯色；必须提供存储
c.Alpha = true                            // 可选：绘制半透明图形

token := "server-generated-unique-token" // 服务端为每次验证码生成不可预测且唯一的 token
image, order, err := c.Generator(token, 240, 120, 4) // 主图、顺序图均为 PNG 字节
if err != nil {
    return err
}

// 将 token 和图片返回给前端；也可以通过独立接口返回 image/png。
response := struct {
    Token string `json:"token"`
    Image string `json:"image"`
    Order string `json:"order"`
}{
    Token: token,
    Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(image),
    Order: "data:image/png;base64," + base64.StdEncoding.EncodeToString(order),
}
_ = response

// 前端提交 token 和按点击顺序排列的原图像素坐标。
err = c.Verify(token, "30,80|120,50|80,100|180,60")
if err != nil {
    return err // 验证失败：检查 errors.Is(err, captcha.ErrCaptchaMismatch) 等
}
```

`Generator(token, width, height, count)` 的宽高均为 120～2048 像素；`count` 为 1～12，传入 0 或负数时随机生成 5～8 个图形。传入背景图片时，图片尺寸不能小于验证码尺寸；生成时会从背景中随机裁剪。

前端可使用 [captcha.js](captcha.js)。下面假设服务端返回上述 JSON，且验证码固定为 4 个图形：

```html
<script src="/captcha/captcha.js"></script>
<button id="captcha-button">点击验证</button>
<script>
  const widget = new Captcha({ width: 240, height: 120, maxClicks: 4 }); // 点击满 4 次触发结果事件
  let token;

  async function openCaptcha() {
    const response = await fetch('/api/captcha'); // 服务端调用 Generator
    if (!response.ok) throw new Error('获取验证码失败');
    const data = await response.json();
    token = data.token;
    widget.setData({ image: data.image, order: data.order, maxClicks: 4 });
    widget.show(document.getElementById('captcha-button')); // 也可使用 show() 居中显示
  }

  document.getElementById('captcha-button').addEventListener('click', openCaptcha);
  widget.addEventListener('captcha-result', async (event) => {
    const response = await fetch('/api/captcha/verify', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, result: event.detail.result }), // 例如 "30,80|120,50|80,100|180,60"
    });
    if (!response.ok) console.error('验证码校验失败，请重新获取');
  });
</script>
```

组件会将页面上的点击位置换算为图片原始像素坐标。`maxClicks` 必须与生成的图形数量一致；为 0 时不限制点击次数，也不会自动触发 `captcha-result`。`widget.undo()`、`widget.reset()` 可撤销或重置点击，`widget.hide()` 隐藏弹窗，`widget.destroy()` 销毁组件。

```go
// 自定义背景和存储
background := image.NewRGBA(image.Rect(0, 0, 400, 200)) // 也可使用已解码的图片
c := captcha.New(background, captcha.NewStore(time.Minute))

// 扩展自定义图形：Contains 接收主图中的绝对像素坐标。
err := c.RegisterShape("square", captcha.ShapeRenderer{
    Contains: func(s captcha.Shape, x, y int) bool {
        return x >= s.X && x < s.X+s.Size && y >= s.Y && y < s.Y+s.Size
    },
}) // 未提供 Draw 时，按 Contains 绘制；回调需支持并发且绘制与命中范围一致
```

`Store` 可由调用方实现 `Set` 和 `Get`，需支持并发。当前 `NewStore` 使用带过期时间的内存缓存，但 `Get` 不会删除记录；`NewFStore` 的 `Get` 会读取后删除文件。若需要严格的一次性验证和原子读取删除，应使用自定义存储实现；不要假定内存存储会在验证后消费验证码。文件存储将 token 用作文件路径的一部分，应仅使用服务端生成的安全 token，并预先创建目录。
