
class Captcha extends EventTarget {
    static _styleInstalled = false;

    constructor(options = {}) {
        super();

        this.options = {
            width: 240, // 默认区域宽度
            height: 120, // 默认区域高度
            maxClicks: 0, // 最大点击次数
            gap: 10,
            zIndex: 2147483647, // 层级--最大
            maskColor: "rgba(0,0,0,.55)", // 背景色
            click_order: '点击顺序', // alt 文本信息 顺序文本展示
            redo: '撤销', // 撤销按钮文案
            reset: '重置', // 重置按钮文案
            captcha: '验证码', // 验证码 alt 文案
            ...options
        };

        this.image = "";
        this.order = "";
        this.points = [];

        this.visible = false;
        this.completed = false;

        this._anchor = null;
        this._fullscreen = false;
        this._bodyOverflow = null;
        this._raf = 0;
        this._destroyed = false;

        this._installStyle();
        this._createElement();
        this._bindEvents();
    }

    // ==========================================
    // CSS
    // ==========================================

    _installStyle() {
        if (Captcha._styleInstalled) return;
        const style = document.createElement("style");
        style.textContent = `.captcha-mask { position: fixed; inset: 0; display: none; background: rgba(0,0,0,.55);}
.captcha-mask.captcha-mask-visible { display: block;}
.captcha-popup { position: fixed; display: none; width: max-content; max-width: calc(100vw - 16px); box-sizing: border-box; font: 14px Arial, sans-serif; color: #333;}
.captcha-popup,.captcha-popup * { box-sizing: border-box;}
.captcha-popup.captcha-visible { display: block;}
.captcha-container { display: flex; flex-direction: column; align-items: stretch; gap: 10px; padding: 12px; max-height: calc(100vh - 16px); overflow: auto; background: #fff; border: 1px solid #e5e7eb; border-radius: 10px; box-shadow: 0 6px 24px rgba(0,0,0,.18);}
.captcha-guide { display: flex; justify-content: space-between; min-width: 0; align-items: center;}
.captcha-order { display: block; max-width: 100%; height: auto; user-select: none; -webkit-user-drag: none;}
.captcha-stage { position: relative; align-self: center; width: fit-content; max-width: 100%; overflow: hidden; line-height: 0; user-select: none;}
.captcha-image { display: block; max-width: 100%; height: auto; object-fit: fill; cursor: crosshair; touch-action: manipulation; -webkit-user-drag: none;}
.captcha-markers { position: absolute; inset: 0; pointer-events: none;}
.captcha-marker { position: absolute; display: flex; align-items: center; justify-content: center; width: 22px; height: 22px; border: 2px solid #fff; border-radius: 50%; background: rgba(20,25,35,.88); color: #fff; font-size: 12px; font-weight: bold; line-height: 1; transform: translate(-50%, -50%);}
.captcha-toolbar { display: flex; align-items: center; gap: 8px; font-size: 12px;}
.captcha-counter { flex: 1; color: #777;}
.captcha-popup button { padding: 5px 10px; border: 1px solid #ddd; border-radius: 5px; background: #fff; color: #333; font-size: 12px; cursor: pointer;}
.captcha-popup button:hover { background: #f5f5f5;}
.captcha-popup button:disabled { opacity: .4; cursor: not-allowed;}
.captcha-arrow { position: absolute; bottom: -6px; left: 50%; width: 11px; height: 11px; background: #fff; border-right: 1px solid #e5e7eb; border-bottom: 1px solid #e5e7eb; transform: translateX(-50%) rotate(45deg); pointer-events: none;}
.captcha-popup.captcha-bottom .captcha-arrow { top: -6px; bottom: auto; transform: translateX(-50%) rotate(225deg);}
.captcha-popup.captcha-center .captcha-arrow { display: none;}`;

        document.head.appendChild(style);
        Captcha._styleInstalled = true;
    }

    // ==========================================
    // DOM
    // ==========================================

    _createElement() {
        this.mask = document.createElement("div");
        this.mask.className = "captcha-mask";
        this.mask.style.zIndex = this.options.zIndex - 1;
        this.mask.style.background = this.options.maskColor;

        this.element = document.createElement("div");
        this.element.className = "captcha-popup";
        this.element.style.zIndex = this.options.zIndex;

        this.element.innerHTML = `<div class="captcha-container">
                <div class="captcha-guide">
                    ${this.options.click_order}<img class="captcha-order" alt="${this.options.click_order}" draggable="false">
                </div>
                <div class="captcha-stage">
                    <img class="captcha-image" alt="${this.options.captcha}" draggable="false">
                    <div class="captcha-markers"></div>
                </div>
                <div class="captcha-toolbar">
                    <span class="captcha-counter">0 次点击</span>
                    <button type="button" class="captcha-undo">${this.options.redo}</button>
                    <button type="button" class="captcha-reset">${this.options.reset}</button>
                </div>
            </div>
            <div class="captcha-arrow"></div>`;

        const $ = selector => this.element.querySelector(selector);

        this.$image = $(".captcha-image");
        this.$order = $(".captcha-order");
        this.$stage = $(".captcha-stage");
        this.$markers = $(".captcha-markers");
        this.$counter = $(".captcha-counter");
        this.$undo = $(".captcha-undo");
        this.$reset = $(".captcha-reset");
        this.$arrow = $(".captcha-arrow");

        document.body.append(this.mask, this.element);

        this._applySize();
    }

    // ==========================================
    // 数据
    // ==========================================

    setData(options = {}) {
        if (this._destroyed) return this;
        if (options.image !== undefined) this.image = options.image || "";
        if (options.order !== undefined) this.order = options.order || "";
        if (options.width !== undefined) this.options.width = options.width;
        if (options.height !== undefined) this.options.height = options.height;
        if (options.redo !== undefined) this.options.redo = options.redo;
        if (options.reset !== undefined) this.options.reset = options.reset;
        if (options.captcha !== undefined) this.options.captcha = options.captcha;
        if (options.click_order !== undefined) this.options.click_order = options.click_order;
        if (options.maxClicks !== undefined) {
            this.options.maxClicks = Math.max(
                0,
                Math.floor(Number(options.maxClicks) || 0)
            );
        }

        this.reset(false);
        this._updateImages();
        this._applySize();
        this._schedulePosition();
        return this;
    }

    _updateImages() {
        this._setImage(this.$image, this.image);
        this._setImage(this.$order, this.order);
    }

    // 直接使用 src，不进行 Base64 转换
    _setImage(element, src) {
        if (src) {
            if (element.getAttribute("src") !== String(src)) {
                element.src = src;
            }
            element.style.display = "block";
        } else {
            element.removeAttribute("src");
            element.style.display = "none";
        }
    }

    // ==========================================
    // 尺寸
    // ==========================================

    _cssSize(value) {
        if (value == null || value === "") return "";
        return typeof value === "number" ||
            /^\d+(\.\d+)?$/.test(String(value))
            ? Number(value) + "px"
            : String(value);
    }

    _applySize() {
        this.$image.style.width = this._cssSize(this.options.width);
        this.$image.style.height = this._cssSize(this.options.height);
    }

    get width() { return this.options.width; }
    set width(value) {
        this.options.width = value;
        this._applySize();
        this._schedulePosition();
    }

    get height() { return this.options.height; }
    set height(value) {
        this.options.height = value;
        this._applySize();
        this._schedulePosition();
    }

    get maxClicks() { return this.options.maxClicks; }
    set maxClicks(value) {
        this.options.maxClicks = Math.max(
            0,
            Math.floor(Number(value) || 0)
        );
        this.reset();
    }

    // ==========================================
    // 显示
    // ==========================================

    /**
     * show()       全屏遮罩居中
     * show(dom)    DOM 上方浮动
     * show(selector) CSS 选择器定位
     * show(x, y)   指定坐标浮动
     */
    show(targetOrX, y) {
        if (this._destroyed) return this;
        let anchor = null;

        if (targetOrX && typeof targetOrX === "object" && typeof targetOrX.getBoundingClientRect === "function") {
            anchor = { element: targetOrX };
        } else if (typeof targetOrX === "string") {
            const element = document.querySelector(targetOrX);
            if (!element || !element.isConnected) {
                throw new Error("Captcha target not found: " + targetOrX);
            }
            anchor = { element };
        } else if (Number.isFinite(targetOrX) && Number.isFinite(y)) {
            anchor = { x: targetOrX, y };
        }

        if (anchor?.element && !anchor.element.isConnected) throw new Error("Captcha target is not connected");

        const wasVisible = this.visible;
        if (this._anchor?.element) this._resizeObserver?.unobserve(this._anchor.element);

        this._anchor = anchor;
        this._fullscreen = !anchor;
        if (this._anchor?.element) this._resizeObserver?.observe(this._anchor.element);

        this.mask.classList.toggle("captcha-mask-visible", this._fullscreen);
        if (this._fullscreen) {
            this._lockBodyScroll();
        } else {
            this._unlockBodyScroll();
        }

        if (this.completed) { this.reset(false); }
        this.element.classList.add("captcha-visible");
        this.visible = true;
        this._updatePosition();
        if (!wasVisible) this._emit("captcha-show", { fullscreen: this._fullscreen });
        return this;
    }

    // ==========================================
    // 隐藏
    // ==========================================

    hide() {
        if (!this.visible) {
            this._unlockBodyScroll();
            return this;
        }
        this.element.classList.remove("captcha-visible");
        this.mask.classList.remove("captcha-mask-visible");
        if (this._anchor?.element) this._resizeObserver?.unobserve(this._anchor.element);
        this.visible = false;
        this._fullscreen = false;
        this._anchor = null;
        this._unlockBodyScroll();
        this._emit("captcha-hide", this._getDetail());
        return this;
    }

    toggle(targetOrX, y) { return this.visible ? this.hide() : this.show(targetOrX, y); }

    // ==========================================
    // 页面滚动锁定
    // ==========================================

    _lockBodyScroll() {
        if (this._bodyOverflow !== null) return;
        this._bodyOverflow = document.body.style.overflow;
        document.body.style.overflow = "hidden";
    }

    _unlockBodyScroll() {
        if (this._bodyOverflow === null) return;
        document.body.style.overflow = this._bodyOverflow;
        this._bodyOverflow = null;
    }

    // ==========================================
    // 定位
    // ==========================================

    _updatePosition() {
        if (!this.visible) return;

        const margin = 8;
        const gap = this.options.gap;

        const vw = document.documentElement.clientWidth;
        const vh = document.documentElement.clientHeight;

        const rect = this.element.getBoundingClientRect();
        const w = rect.width;
        const h = rect.height;

        let left;
        let top;
        let centerX;
        let placement = "top";

        this.element.classList.remove("captcha-bottom", "captcha-center");

        const anchor = this._anchor;
        if (this._fullscreen || !anchor) {
            left = (vw - w) / 2;
            top = (vh - h) / 2;
            this.element.classList.add("captcha-center");
        } else if (anchor.element) {
            if (!anchor.element.isConnected) return this.hide();

            const r = anchor.element.getBoundingClientRect();
            centerX = r.left + r.width / 2;
            left = centerX - w / 2;
            const above = r.top - gap - margin;
            const below = vh - r.bottom - gap - margin;

            if (h <= above) {
                top = r.top - h - gap;
            } else if (h <= below) {
                top = r.bottom + gap;
                placement = "bottom";
            } else if (above >= below) {
                top = r.top - h - gap;
            } else {
                top = r.bottom + gap;
                placement = "bottom";
            }
        } else {
            centerX = anchor.x;
            left = centerX - w / 2;
            top = anchor.y - h - gap;
            if (top < margin) {
                top = anchor.y + gap;
                placement = "bottom";
            }
        }

        left = Math.max(margin, Math.min(left, vw - w - margin));
        top = Math.max(margin, Math.min(top, vh - h - margin));

        this.element.style.left = left + "px";
        this.element.style.top = top + "px";
        if (placement === "bottom") this.element.classList.add("captcha-bottom");

        if (anchor) {
            const arrowX = Math.max(12, Math.min(centerX - left, w - 12));
            this.$arrow.style.left = arrowX + "px";
        }
    }

    _schedulePosition() {
        if (!this.visible || this._raf) return;
        this._raf = requestAnimationFrame(() => {
            this._raf = 0;
            this._updatePosition();
        });
    }

    // ==========================================
    // 点击坐标
    // ==========================================

    _handleClick(event) {
        if (!this.visible || this.completed) return;

        const img = this.$image;
        if (!img.complete || !img.naturalWidth || !img.naturalHeight) return;

        const max = this.options.maxClicks;
        if (max > 0 && this.points.length >= max) return;

        const rect = img.getBoundingClientRect();
        if (!rect.width || !rect.height) return;

        const dx = event.clientX - rect.left;
        const dy = event.clientY - rect.top;
        if (dx < 0 || dx >= rect.width || dy < 0 || dy >= rect.height) return;

        // 换算为原始图片像素坐标
        const x = Math.floor(dx * img.naturalWidth / rect.width);
        const y = Math.floor(dy * img.naturalHeight / rect.height);

        this.points.push({
            x: Math.max(0, Math.min(img.naturalWidth - 1, x)),
            y: Math.max(0, Math.min(img.naturalHeight - 1, y))
        });
        this._renderMarkers();
        const detail = this._getDetail();

        if (detail.complete) {
            this.completed = true;
            this.hide();
            this._emit("captcha-change", detail);
            this._emit("captcha-result", detail);
        } else {
            this._emit("captcha-change", detail);
        }
    }

    // ==========================================
    // 点击标记
    // ==========================================

    _renderMarkers() {
        this.$markers.replaceChildren();
        const w = this.$image.naturalWidth;
        const h = this.$image.naturalHeight;
        if (w && h) {
            this.points.forEach((point, index) => {
                const marker = document.createElement("span");
                marker.className = "captcha-marker";
                marker.textContent = index + 1;
                marker.style.left = ((point.x + 0.5) / w * 100) + "%";
                marker.style.top = ((point.y + 0.5) / h * 100) + "%";
                this.$markers.appendChild(marker);
            });
        }
        this._updateToolbar();
    }

    _updateToolbar() {
        const count = this.points.length;
        const max = this.options.maxClicks;
        this.$counter.textContent = max > 0 ? `${count} / ${max}` : `${count} 次点击`;
        this.$undo.disabled = count === 0 || this.completed;
        this.$reset.disabled = count === 0;
    }

    // ==========================================
    // 操作
    // ==========================================

    undo() {
        if (this.completed || !this.points.length) return this;
        this.points.pop();
        this._renderMarkers();
        this._emit("captcha-change", this._getDetail());
        return this;
    }

    reset(emit = true) {
        this.points = [];
        this.completed = false;
        this._renderMarkers();
        if (emit) this._emit("captcha-change", this._getDetail());
        return this;
    }

    // ==========================================
    // 获取结果
    // ==========================================

    getPoints() { return this.points.map(p => ({ ...p })); }
    getResult() { return this.points.map(p => `${p.x},${p.y}`).join("|"); }
    isComplete() { return this.options.maxClicks > 0 && this.points.length === this.options.maxClicks; }

    _getDetail() {
        return {
            points: this.getPoints(),
            result: this.getResult(),
            count: this.points.length,
            complete: this.isComplete()
        };
    }

    // ==========================================
    // 事件
    // ==========================================

    _emit(name, detail = {}) { this.dispatchEvent(new CustomEvent(name, { detail })); }

    _bindEvents() {
        this._onImageClick = e => this._handleClick(e);

        this._onMaskClick = e => {
            if (e.target === this.mask) {
                this.hide();
            }
        };

        this._onOutsideClick = e => {
            if (!this.visible || this._fullscreen) return;
            if (this.element.contains(e.target)) return;
            if (this._anchor?.element?.contains(e.target)) return;
            this.hide();
        };

        this._onKeyDown = e => {
            if (e.key === "Escape" && this.visible) {
                this.hide();
            }
        };

        this._onViewportChange = () => {
            this._schedulePosition();
        };

        this.$image.addEventListener("click", this._onImageClick);
        this.$undo.addEventListener("click", () => this.undo());
        this.$reset.addEventListener("click", () => this.reset());

        this.mask.addEventListener("click", this._onMaskClick);

        document.addEventListener("pointerdown", this._onOutsideClick, true);
        document.addEventListener("keydown", this._onKeyDown);

        window.addEventListener("resize", this._onViewportChange);
        window.addEventListener("scroll", this._onViewportChange, true);

        this.$image.addEventListener("load", this._onViewportChange);
        this.$order.addEventListener("load", this._onViewportChange);

        if (typeof ResizeObserver !== "undefined") {
            this._resizeObserver = new ResizeObserver(this._onViewportChange);
            this._resizeObserver.observe(this.element);
        }
    }

    // ==========================================
    // 销毁
    // ==========================================

    destroy() {
        if (this._destroyed) return;

        this.hide();

        this.$image.removeEventListener("click", this._onImageClick);
        this.mask.removeEventListener("click", this._onMaskClick);

        document.removeEventListener("pointerdown", this._onOutsideClick, true);
        document.removeEventListener("keydown", this._onKeyDown);

        window.removeEventListener("resize", this._onViewportChange);
        window.removeEventListener("scroll", this._onViewportChange, true);

        this.$image.removeEventListener("load", this._onViewportChange);
        this.$order.removeEventListener("load", this._onViewportChange);

        this._resizeObserver?.disconnect();

        if (this._raf) {
            cancelAnimationFrame(this._raf);
            this._raf = 0;
        }

        this.element.remove();
        this.mask.remove();
        this._destroyed = true;
    }
}
