
class CaptchaWidget extends HTMLElement {
    constructor() {
        super();

        this.attachShadow({ mode: "open" });

        this._image = "";
        this._order = "";
        this._width = null;
        this._height = null;
        this._maxClicks = 0;
        this._points = [];

        this._target = null;
        this._visible = true;
        this._completed = false;
        this._gap = 10;
        this._raf = 0;

        this.shadowRoot.innerHTML = `
            <style>
                :host {
                    display: inline-block;
                    font-family: Arial, sans-serif;
                    font-size: 14px;
                    color: #333;
                    box-sizing: border-box;
                }

                :host([hidden]) {
                    display: none !important;
                }

                :host([floating]) {
                    position: fixed;
                    z-index: 99999;
                    margin: 0;
                    padding: 0;
                    border: none;
                    overflow: visible;
                    background: transparent;
                }

                .container {
                    display: flex;
                    flex-direction: column;
                    gap: 10px;
                }

                :host([floating]) .container {
                    padding: 12px;
                    border: 1px solid #e5e7eb;
                    border-radius: 10px;
                    background: #fff;
                    box-shadow: 0 6px 24px rgba(0,0,0,.15);
                }

                .guide {
                    display: flex;
                    align-items: center;
                    justify-content: center;
                    min-height: 30px;
                    min-width: 0;
                }

                .guide img {
                    display: block;
                    max-width: 100%;
                    height: auto;
                }

                .stage {
                    position: relative;
                    align-self: center;
                    width: fit-content;
                    max-width: 100%;
                    overflow: hidden;
                    user-select: none;
                    -webkit-user-select: none;
                    line-height: 0;
                }

                .main-image {
                    display: block;
                    max-width: 100%;
                    height: auto;
                    object-fit: fill;
                    cursor: crosshair;
                    -webkit-user-drag: none;
                    touch-action: manipulation;
                }

                .markers {
                    position: absolute;
                    inset: 0;
                    pointer-events: none;
                }

                .marker {
                    position: absolute;
                    width: 22px;
                    height: 22px;
                    transform: translate(-50%, -50%);
                    border-radius: 50%;
                    background: rgba(20,25,35,.85);
                    border: 2px solid #fff;
                    color: #fff;
                    font-size: 12px;
                    font-weight: bold;
                    display: flex;
                    align-items: center;
                    justify-content: center;
                    box-sizing: border-box;
                    line-height: normal;
                }

                .toolbar {
                    display: flex;
                    align-items: center;
                    gap: 8px;
                    font-size: 12px;
                    line-height: normal;
                }

                .counter {
                    margin-right: auto;
                    color: #777;
                }

                button {
                    border: 1px solid #ddd;
                    border-radius: 5px;
                    background: #fff;
                    padding: 5px 10px;
                    cursor: pointer;
                    color: #333;
                    white-space: nowrap;
                }

                button:hover {
                    background: #f5f5f5;
                }

                button:disabled {
                    opacity: .4;
                    cursor: not-allowed;
                }

                .arrow {
                    display: none;
                    position: absolute;
                    width: 10px;
                    height: 10px;
                    background: #fff;
                    border-right: 1px solid #e5e7eb;
                    border-bottom: 1px solid #e5e7eb;
                    transform: translateX(-50%) rotate(45deg);
                    bottom: -5px;
                    pointer-events: none;
                }

                :host([floating]) .arrow {
                    display: block;
                }

                :host([placement="bottom"]) .arrow {
                    bottom: auto;
                    top: -5px;
                    transform: translateX(-50%) rotate(225deg);
                }
            </style>

            <div class="container">
                <div class="guide">
                    <img class="order-image"
                         alt="点击顺序提示"
                         draggable="false" />
                </div>

                <div class="stage">
                    <img class="main-image"
                         alt="图形验证码"
                         draggable="false" />
                    <div class="markers"></div>
                </div>

                <div class="toolbar">
                    <span class="counter">0 次点击</span>
                    <button type="button" class="undo">撤销</button>
                    <button type="button" class="reset">重置</button>
                </div>
            </div>

            <div class="arrow"></div>
        `;

        const $ = selector => this.shadowRoot.querySelector(selector);

        this.$image = $(".main-image");
        this.$order = $(".order-image");
        this.$markers = $(".markers");
        this.$counter = $(".counter");
        this.$undo = $(".undo");
        this.$reset = $(".reset");
        this.$arrow = $(".arrow");

        this.$image.addEventListener("click", e => {
            this._handleClick(e);
        });

        this.$undo.addEventListener("click", () => this.undo());
        this.$reset.addEventListener("click", () => this.reset());

        this.$image.addEventListener("load", () => {
            this._renderMarkers();
            this._schedulePosition();
        });

        this.$order.addEventListener("load", () => {
            this._schedulePosition();
        });

        // 绑定按钮事件
        this._onTargetClick = () => {
            this.toggle();
        };

        // 点击组件外部自动隐藏
        this._onOutsideClick = e => {
            if (!this._target || !this._visible) return;

            const path = e.composedPath();

            if (path.includes(this) ||
                path.includes(this._target)) {
                return;
            }

            this.hide();
        };

        // ESC 关闭
        this._onKeyDown = e => {
            if (e.key === "Escape" && this._target) {
                this.hide();
            }
        };

        this._onViewportChange = () => {
            this._schedulePosition();
        };

        this._resizeObserver =
            typeof ResizeObserver !== "undefined"
                ? new ResizeObserver(this._onViewportChange)
                : null;

        this._updateImages();
        this._updateToolbar();
    }

    // ------------------------------------------
    // 生命周期
    // ------------------------------------------

    static get observedAttributes() {
        return [
            "image",
            "order",
            "width",
            "height",
            "max-clicks",
            "bind"
        ];
    }

    attributeChangedCallback(name, oldValue, newValue) {
        if (oldValue === newValue) return;

        switch (name) {
            case "image":
                this.image = newValue;
                break;

            case "order":
                this.order = newValue;
                break;

            case "width":
                this.width = newValue;
                break;

            case "height":
                this.height = newValue;
                break;

            case "max-clicks":
                this.maxClicks = newValue;
                break;

            case "bind":
                if (this.isConnected) {
                    if (newValue) {
                        this.bind(newValue);
                    } else {
                        this.unbind();
                    }
                }
                break;
        }
    }

    connectedCallback() {
        this._applySize();

        const target = this.getAttribute("bind");

        if (target) {
            this.bind(target);
        } else if (this._target) {
            this._attachListeners();
        }
    }

    disconnectedCallback() {
        this._detachListeners();
        this._closePopover();

        if (this._raf) {
            cancelAnimationFrame(this._raf);
            this._raf = 0;
        }
    }

    // ------------------------------------------
    // 属性
    // ------------------------------------------

    set image(value) {
        this._image = value || "";
        this.reset(false);
        this._updateImages();
    }

    get image() {
        return this._image;
    }

    set order(value) {
        this._order = value || "";
        this.reset(false);
        this._updateImages();
    }

    get order() {
        return this._order;
    }

    set width(value) {
        this._width = value;
        this._applySize();
    }

    get width() {
        return this._width;
    }

    set height(value) {
        this._height = value;
        this._applySize();
    }

    get height() {
        return this._height;
    }

    set maxClicks(value) {
        this._maxClicks = Math.max(
            0,
            Math.floor(Number(value) || 0)
        );

        this.reset(false);
    }

    get maxClicks() {
        return this._maxClicks;
    }

    get visible() {
        return this._visible;
    }

    // ------------------------------------------
    // 数据初始化
    // ------------------------------------------

    setData(options = {}) {
        if (options.image !== undefined) {
            this._image = options.image || "";
        }

        if (options.order !== undefined) {
            this._order = options.order || "";
        }

        if (options.width !== undefined) {
            this._width = options.width;
        }

        if (options.height !== undefined) {
            this._height = options.height;
        }

        if (options.maxClicks !== undefined) {
            this._maxClicks = Math.max(
                0,
                Math.floor(Number(options.maxClicks) || 0)
            );
        }

        this.reset(false);
        this._updateImages();
        this._applySize();
        this._schedulePosition();
    }

    // ------------------------------------------
    // 按钮绑定
    // ------------------------------------------

    bind(target, options = {}) {
        if (typeof target === "string") {
            target = document.querySelector(target);
        }

        if (!(target instanceof HTMLElement)) {
            throw new Error("Invalid captcha target");
        }

        if (target === this || this.contains(target)) {
            throw new Error("Invalid captcha binding");
        }

        // 清理旧绑定
        this.unbind();

        this._target = target;

        this._gap = Number.isFinite(options.gap)
            ? Math.max(0, options.gap)
            : 10;

        this.setAttribute("floating", "");

        // 支持 Popover API 时使用浏览器顶层，
        // 避免被父容器 overflow:hidden 裁剪。
        if (typeof this.showPopover === "function") {
            this.setAttribute("popover", "manual");
        }

        this._target.setAttribute("aria-expanded", "false");

        this._visible = false;
        this.hidden = true;

        if (this.isConnected) {
            this._attachListeners();
        }

        return this;
    }

    unbind() {
        this._detachListeners();
        this._closePopover();

        if (this._target) {
            this._target.removeAttribute("aria-expanded");
        }

        this._target = null;

        this.removeAttribute("floating");
        this.removeAttribute("placement");
        this.removeAttribute("popover");

        this.style.left = "";
        this.style.top = "";
        this.style.right = "";
        this.style.bottom = "";
        this.style.inset = "";
        this.style.maxWidth = "";

        this.hidden = false;
        this._visible = true;

        return this;
    }

    _attachListeners() {
        if (!this._target) return;

        this._target.addEventListener(
            "click", this._onTargetClick
        );

        document.addEventListener(
            "pointerdown", this._onOutsideClick, true
        );

        document.addEventListener(
            "keydown", this._onKeyDown
        );

        window.addEventListener(
            "resize", this._onViewportChange
        );

        window.addEventListener(
            "scroll", this._onViewportChange, true
        );

        this._resizeObserver?.observe(this);
        this._resizeObserver?.observe(this._target);
    }

    _detachListeners() {
        this._target?.removeEventListener(
            "click", this._onTargetClick
        );

        document.removeEventListener(
            "pointerdown", this._onOutsideClick, true
        );

        document.removeEventListener(
            "keydown", this._onKeyDown
        );

        window.removeEventListener(
            "resize", this._onViewportChange
        );

        window.removeEventListener(
            "scroll", this._onViewportChange, true
        );

        this._resizeObserver?.disconnect();
    }

    // ------------------------------------------
    // 显示和隐藏
    // ------------------------------------------

    show() {
        if (this._visible) return this;

        if (this._target && !this._target.isConnected) {
            return this;
        }

        // 完成后再次打开，清除上一轮点击记录。
        if (this._completed) {
            this.reset(false);
        }

        this.hidden = false;
        this._visible = true;

        if (this._target) {
            if (this.hasAttribute("popover") &&
                typeof this.showPopover === "function") {
                this.showPopover();
            }

            this._target.setAttribute("aria-expanded", "true");

            this._updatePosition();
            this._schedulePosition();
        }

        this._emit("captcha-show");

        return this;
    }

    hide() {
        if (!this._visible) return this;

        this._closePopover();

        this.hidden = true;
        this._visible = false;

        this._target?.setAttribute("aria-expanded", "false");

        this._emit("captcha-hide");

        return this;
    }

    toggle() {
        return this._visible ? this.hide() : this.show();
    }

    _closePopover() {
        if (this.hasAttribute("popover") &&
            typeof this.hidePopover === "function" &&
            this.matches(":popover-open")) {
            this.hidePopover();
        }
    }

    // ------------------------------------------
    // 浮动定位
    // ------------------------------------------

    _schedulePosition() {
        if (!this._target || !this._visible) return;

        if (this._raf) return;

        this._raf = requestAnimationFrame(() => {
            this._raf = 0;
            this._updatePosition();
        });
    }

    _updatePosition() {
        if (!this._target || !this._visible) return;

        const margin = 8;
        const viewportW = document.documentElement.clientWidth;
        const viewportH = document.documentElement.clientHeight;

        this.style.maxWidth =
            Math.max(1, viewportW - margin * 2) + "px";

        this.style.inset = "auto";

        const anchor = this._target.getBoundingClientRect();
        const popup = this.getBoundingClientRect();

        const w = popup.width;
        const h = popup.height;

        const center = anchor.left + anchor.width / 2;

        let left = center - w / 2;
        let top = anchor.top - h - this._gap;

        let placement = "top";

        // 优先展示在按钮上方。
        // 上方不足、下方空间更大时，自动翻转。
        const spaceAbove = anchor.top;
        const spaceBelow = viewportH - anchor.bottom;

        if (top < margin && spaceBelow > spaceAbove) {
            top = anchor.bottom + this._gap;
            placement = "bottom";
        }

        // 防止超出视口左右边界
        left = Math.max(
            margin,
            Math.min(left, viewportW - w - margin)
        );

        // 防止超出视口上下边界
        top = Math.max(
            margin,
            Math.min(top, viewportH - h - margin)
        );

        this.style.left = `${left}px`;
        this.style.top = `${top}px`;

        this.setAttribute("placement", placement);

        // 小箭头指向绑定按钮
        const arrowX = Math.max(
            10,
            Math.min(center - left, w - 10)
        );

        this.$arrow.style.left = `${arrowX}px`;
    }

    // ------------------------------------------
    // 图片处理
    // ------------------------------------------

    _toDataURL(value) {
        if (!value) return "";

        value = String(value).trim();

        return value;
    }

    _updateImages() {
        this._setImage(this.$image, this._image);
        this._setImage(this.$order, this._order);
    }

    _setImage(element, value) {
        if (value) {
            element.src = this._toDataURL(value);
            element.style.display = "block";
        } else {
            element.removeAttribute("src");
            element.style.display = "none";
        }
    }

    _cssSize(value) {
        if (value === null ||
            value === undefined ||
            value === "") {
            return "";
        }

        if (typeof value === "number" ||
            /^\d+(\.\d+)?$/.test(String(value))) {
            return Number(value) + "px";
        }

        return String(value);
    }

    _applySize() {
        this.$image.style.width = this._cssSize(this._width);
        this.$image.style.height = this._cssSize(this._height);

        this._schedulePosition();
    }

    // ------------------------------------------
    // 点击位置收集
    // ------------------------------------------

    _handleClick(event) {
        if (!this._visible || this._completed) return;

        const img = this.$image;

        if (!img.complete ||
            !img.naturalWidth ||
            !img.naturalHeight) {
            return;
        }

        if (this._maxClicks > 0 &&
            this._points.length >= this._maxClicks) {
            return;
        }

        const rect = img.getBoundingClientRect();

        if (!rect.width || !rect.height) return;

        const relativeX = event.clientX - rect.left;
        const relativeY = event.clientY - rect.top;

        if (relativeX < 0 || relativeX >= rect.width ||
            relativeY < 0 || relativeY >= rect.height) {
            return;
        }

        // 显示坐标转换为原始图片像素坐标
        const x = Math.floor(
            relativeX * img.naturalWidth / rect.width
        );

        const y = Math.floor(
            relativeY * img.naturalHeight / rect.height
        );

        this._points.push({
            x: Math.max(0, Math.min(img.naturalWidth - 1, x)),
            y: Math.max(0, Math.min(img.naturalHeight - 1, y))
        });

        this._renderMarkers();

        const detail = this._getDetail();

        // 达到指定次数
        if (detail.complete) {
            this._completed = true;

            // 先隐藏，再返回结果
            this.hide();

            this._emit("captcha-change", detail);
            this._emit("captcha-result", detail);

            return;
        }

        this._emit("captcha-change", detail);
    }

    // ------------------------------------------
    // 点击标记
    // ------------------------------------------

    _renderMarkers() {
        this.$markers.replaceChildren();

        const w = this.$image.naturalWidth;
        const h = this.$image.naturalHeight;

        if (w && h) {
            this._points.forEach((point, index) => {
                const marker = document.createElement("span");

                marker.className = "marker";
                marker.textContent = index + 1;

                marker.style.left =
                    `${(point.x + 0.5) / w * 100}%`;

                marker.style.top =
                    `${(point.y + 0.5) / h * 100}%`;

                this.$markers.appendChild(marker);
            });
        }

        this._updateToolbar();
    }

    _updateToolbar() {
        const count = this._points.length;

        this.$counter.textContent =
            this._maxClicks > 0
                ? `${count} / ${this._maxClicks}`
                : `${count} 次点击`;

        this.$undo.disabled = count === 0 || this._completed;
        this.$reset.disabled = count === 0;
    }

    // ------------------------------------------
    // 撤销、重置、结果
    // ------------------------------------------

    undo() {
        if (this._completed || !this._points.length) {
            return this;
        }

        this._points.pop();
        this._renderMarkers();
        this._emit("captcha-change", this._getDetail());

        return this;
    }

    reset(emit = true) {
        this._points = [];
        this._completed = false;

        this._renderMarkers();

        if (emit) {
            this._emit("captcha-change", this._getDetail());
        }

        return this;
    }

    getPoints() {
        return this._points.map(p => ({ ...p }));
    }

    getResult() {
        return this._points
            .map(p => `${p.x},${p.y}`)
            .join("|");
    }

    isComplete() {
        return this._maxClicks > 0 &&
            this._points.length === this._maxClicks;
    }

    _getDetail() {
        return {
            points: this.getPoints(),
            result: this.getResult(),
            count: this._points.length,
            complete: this.isComplete()
        };
    }

    _emit(name, detail = {}) {
        this.dispatchEvent(new CustomEvent(name, {
            detail,
            bubbles: true,
            composed: true
        }));
    }
}

if (!customElements.get("captcha-widget")) {
    customElements.define("captcha-widget", CaptchaWidget);
}
