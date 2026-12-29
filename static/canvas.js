class SVGPath2D extends Path2D{
  constructor(x, y, scale, parts = []) {
    super(parts.join(' '));

    this.x = x;
    this.y = y;
    this.scale = scale;
    this.parts = parts;
  }

  lineTo(x, y) {
    if (this.parts.length == 0) {
      this.parts.push(`M${x} ${y}`);
    }
    this.parts.push(`L${x} ${y}`);

    super.lineTo(x, y);
  }

  toSVGString() {
    return this.parts.join(' ');
  }
}

class ImageObject {
  constructor(redraw, obj) {
    if (!obj.image_source) {
      throw new Error(`invalid object: ${JSON.stringify(obj)}`);
    }

    this.loaded = false;
    this.image = document.createElement("img");
    this.image.src = obj.image_source;
    this.image.addEventListener("load", () => {
      this.data.width = this.image.width;
      this.data.height = this.image.height;
      this.loaded = true;
      window.requestAnimationFrame(redraw);
    });

    this.data = obj;
  }

  get type() { return this.data.type; }

  get x() { return this.data.x; }
  set x(val) { this.data.x = val; }

  get y() { return this.data.y; }
  set y(val) { this.data.y = val; }

  get width() { return this.data.width; }
  get height() { return this.data.height; }

  draw(ctx) {
    if (!this.loaded) {
      ctx.save();
      ctx.fillStyle = "rgba(0, 0, 0, 0.1)";
      ctx.fillRect(this.data.x, this.data.y, this.data.width, this.data.height);
      ctx.restore();
      return;
    }

    ctx.drawImage(this.image, this.data.x, this.data.y);
  }

  toJSON() {
    return this.data;
  }
}

class Canvas {
  constructor(canvas, controls, window = null) {
    this.canvas = canvas;

    this.id = null;
    this.objectURL = null;
    for (let el = this.canvas; el != null; el = el.parentElement) {
      if (el.dataset.hasOwnProperty("id")) {
        this.id = el.dataset["id"];
        this.objectURL = el.dataset["url"];
        break;
      }
    }
    if (this.id == null) {
      throw new Error("could not find data-id property");
    }
    if (this.objectURL == null) {
      throw new Error("could not find data-url property");
    }

    if (window) {
      this.canvas.width = window.innerWidth;
      this.canvas.height = window.innerHeight;
    } else {
      let rect = canvas.getBoundingClientRect();
      this.canvas.width = rect.width;
      this.canvas.height = rect.height;
    }
    this.context = canvas.getContext('2d');

    this.action = null;
    this.lastEv = null;
    this.path = null;
    this.lastOffsetX = 0;
    this.lastOffsetY = 0;
    this.editOffsetX = 0;
    this.editOffsetY = 0;

    this.evCache = [];
    this.startDiff = -1;

    this.worldPos = {x: 0, y: 0};
    this.pixelPos = {
      offsetX: 0,
      offsetY: 0,
    };
    this.scale = 1;

    this.currentObject = null;

    this.objects = [];
    this.redoObjects = [];
    if (localStorage.hasOwnProperty(`objects-${this.id}`)) {
      let oldObjects = JSON.parse(localStorage.getItem(`objects-${this.id}`));
      for (let obj of oldObjects) {
        try {
          this.objects.push(this.prepareObject(obj));
        } catch(err) {
          console.error(err);
        }
      }
    }
    setTimeout(async () => this.load(), 1);

    this.controls = controls;

    this.debugInfo = document.createElement("span");
    this.debugInfo.style = "font-family: monospace; font-size: smaller;";

    this.drawMode = document.createElement("select");
    let addOption = (name, icon) => {
      let el = document.createElement("option");
      el.value = name;
      el.textContent = icon;
      el.title = name;
      this.drawMode.appendChild(el);
    };
    addOption("pan", "👆");
    addOption("paint", "🎨");
    addOption("edit", "🔧");
    addOption("text", "🔡");

    this.status = document.createElement("span");
    this.saveButton = document.createElement("button");
    this.saveButton.textContent = "💾";

    this.undo = document.createElement("button")
    this.undo.disabled = this.objects.length == 0 ? "disabled" : "";
    this.undo.textContent = "undo";
    this.redo = document.createElement("button")
    this.redo.disabled = "disabled";
    this.redo.textContent = "redo";

    this.fullscreen = document.createElement("button")
    this.fullscreen.textContent = "⛶";

    this.parameters = document.createElement("div");
    this.parameters.id = "parameters";

    this.textParameters = [
      (() => {
        let el = document.createElement("textarea");
        el.placeholder = "text";
        return el;
      })(),
      (() => {
        let el = document.createElement("input");
        el.type = "text";
        el.placeholder = "bold 16px serif";
        return el;
      })(),
    ];
    this.textParameters.forEach((p) => {
      let div = document.createElement("div");
      div.appendChild(p);
      this.parameters.appendChild(div);
    });

    this.steps = document.createElement("details");

    this.canvasStyle = document.createElement("style");
    this.canvasStyle.textContent = `
      .canvas details {
        position: absolute;
        top: 5em;
        right: 0;
        padding: 0.5ex;
      }

      .canvas details:open {
        bottom: 0;
        overflow-y: scroll;
        overflow-x: hidden;
        background-color: rgba(200, 200, 200, 0.2);
      }

      .canvas details li:hover {
        background-color: rgba(200, 200, 200, 0.2);
      }
    `;

    for (let el of [this.debugInfo, this.status, this.saveButton, this.undo, this.redo, this.drawMode, this.fullscreen, this.parameters, this.steps, this.canvasStyle]) {
      this.controls.appendChild(el);
      this.controls.appendChild(document.createTextNode(" "));
    }

    this.setupEvents();
  }

  prepareObject(obj) {
    switch (obj.type) {
      case "path":
        obj = {type: "path", x: obj.x || obj.path.x, y: obj.y || obj.path.y, path: new SVGPath2D(obj.path.x, obj.path.y, obj.path.scale || 1, obj.path.parts)};
        break;
      case "image":
        obj = new ImageObject(this.draw.bind(this), obj);
        break;
      case "text":
        if (!obj.width || !obj.height) {
          this.context.save();
          if (obj.font) {
            this.context.font = obj.font;
          }
          let size = this.context.measureText(obj.text);
          obj.width = size.width;
          obj.height = -size.actualBoundingBoxAscent;
          this.context.restore();
        }
      default:
        break;
    }
    return obj;
  }

  setupEvents() {
    let factor = 1.0;
    let scheduleScale = debounce(() => {
      const scalePosX = (this.pixelPos.offsetX) / this.scale;
      const scalePosY = (this.pixelPos.offsetY) / this.scale;

      this.scale *= factor;

      this.pixelPos.offsetX = scalePosX * this.scale;
      this.pixelPos.offsetY = scalePosY * this.scale;

      window.requestAnimationFrame(() => this.draw());
    }, 7);

    this.canvas.addEventListener("pointermove", (ev) => {
      // for paste
      this.lastOffsetX = ev.offsetX;
      this.lastOffsetY = ev.offsetY;

      const index = this.evCache.findIndex(
        (cachedEv) => cachedEv.pointerId === ev.pointerId,
      );
      this.evCache[index] = ev;

      // If two pointers are down, check for pinch gestures
      if (this.evCache.length === 2) {
        this.action = null;

        // Calculate the distance between the two pointers
        const curDiff = Math.hypot(
          this.evCache[0].clientX - this.evCache[1].clientX,
          this.evCache[0].clientY - this.evCache[1].clientY,
        );

        if (this.startDiff > 0) {
          const changeAmount = curDiff / this.startDiff;
          if (changeAmount < 0.7) {
            factor = 0.9;
          } else if (changeAmount > 1.4) {
            factor = 1.1;
          }
          scheduleScale();
        }

        // Cache the distance for the next move event
        if (this.startDiff == -1) {
          this.startDiff = curDiff;
        }
      }

      if (this.action == "draw") {
        let pos = this.pixelToWorld(ev.offsetX, ev.offsetY);
        this.path.lineTo(pos.x, pos.y);
      }

      if (this.action == "edit" && this.currentObject) {
        let pos = this.pixelToWorld(ev.offsetX, ev.offsetY);
        // if (pos.x >= this.currentObject.x && pos.x <= this.currentObject.x + this.currentObject.width && pos.y >= this.currentObject.y && pos.y <= this.currentObject.y + this.currentObject.height) {
          this.currentObject.x = pos.x - this.editOffsetX;
          this.currentObject.y = pos.y - this.editOffsetY;
        // }
      }

      if (this.action) {
        window.requestAnimationFrame(() => this.draw(ev));
      }
    });

    this.canvas.addEventListener("pointerdown", (ev) => {
      this.evCache.push(ev);

      let action = null;
      switch (ev.pointerType) {
        case "mouse":
          if (ev.button == 1) {
            action = "move";
          } else if (ev.button == 0 && this.drawMode.value == "edit") {
            action = "edit";
          } else if (ev.button == 0 && this.drawMode.value == "paint") {
            action = "draw";
            let pos = this.pixelToWorld(ev.offsetX, ev.offsetY);
            this.path = new SVGPath2D(pos.x, pos.y, this.scale);
          } else if (ev.button == 0 && this.drawMode.value == "pan") {
              action = "move";
          } else if (ev.button == 0 && this.drawMode.value == "text") {
            action = "text";
          }
          break;
      }

      if (action == null) {
        return;
      }

      this.action = action;
      this.lastEv = ev;

      switch (this.action) {
      case "move":
        // check if we are in an object, if yes, select that and edit it (i.e. move it around)
        this.currentObject = null;
        this.currentObjectId = null;

        let pos = this.pixelToWorld(ev.offsetX, ev.offsetY);
        for (let objId = this.objects.length - 1; objId >= 0; objId--) {
          let obj = this.objects[objId];
          // TODO: fix selecting fonts wrong (let objects choose if they contain something?)
          if (pos.x >= obj.x && pos.x <= obj.x + obj.width && pos.y >= obj.y && pos.y <= obj.y + obj.height) {
            this.action = "edit";

            this.currentObject = obj;
            this.currentObjectId = objId;
            console.log("selected", this.currentObjectId);

            this.editorEl.value = JSON.stringify(obj, "", "  ");
            this.editorEl.disabled = "";

            this.editOffsetX = pos.x - obj.x;
            this.editOffsetY = pos.y - obj.y;

            break;
          }
        }

        window.requestAnimationFrame(() => this.draw(ev));
        break;
      }
    });

    this.canvas.addEventListener("touchstart", (ev) => {
      ev.preventDefault();

      let action = null;
      if (ev.touches.length == 1 && this.drawMode.value == "paint") {
        action = "draw";
        this.path = new SVGPath2D(ev.touches[0].clientX, ev.touches[0].clientY, this.scale);
      } else if (ev.touches.length == 2 || this.drawMode.value == "pan") {
        action = "move";
        // FIXME: get diff from touches ...
      }

      if (action == null) {
        return;
      }

      this.action = action;
      this.lastEv = ev;
    });

    this.canvas.addEventListener("pointerup", (ev) => {
      const index = this.evCache.findIndex(
        (cachedEv) => cachedEv.pointerId === ev.pointerId,
      );
      this.evCache.splice(index, 1);

      if (this.evCache.length < 2) {
        this.startDiff = -1;
      }

      let pos = this.pixelToWorld(ev.offsetX, ev.offsetY);
      switch (this.action) {
        case "move":
          this.moveBy(ev.offsetX, ev.offsetY);
          break;
        case "edit":
          if (Math.abs(this.lastEv.offsetX - ev.offsetX) > 5 && Math.abs(this.lastEv.offsetY - ev.offsetY) > 5) {
            this.currentObject.x = pos.x - this.editOffsetX;
            this.currentObject.y = pos.y - this.editOffsetY;

            this.saveLocal();
          }

          this.action = null;
          this.lastEv = null;
          this.editOffsetX = 0;
          this.editOffsetY = 0;
          break;
        case "draw":
          if (this.path.parts.length == 0) {
              this.objects.push({type: "rect", x: this.path.x, y: this.path.y, width: 1, height: 1});
          } else {
            this.objects.push({type: "path", x: this.path.x, y: this.path.y, path: this.path});
          }
          this.undo.disabled = "";

          this.saveLocal();

          this.path = null;
          this.action = null;
          this.lastEv = null;
          break;
        case "text":
          this.objects.push({type: "text", x: pos.x, y: pos.y, text: this.textParameters[0].value, font: this.textParameters[1].value});
          this.saveLocal()

          window.requestAnimationFrame(() => this.draw());

          this.action = null;
          break;
        case null:
          break;
        default:
          console.error(`unknown action ${this.action}`);
      }
    });

    this.canvas.addEventListener("pointerleave", (ev) => {
      switch (this.action) {
        case "move":
          this.moveBy(ev.offsetX, ev.offsetY);
          break;
        case null:
          break;
        default:
          console.error(`unknown action ${this.action}`);
      }

      this.action = null;
      this.lastEv = null;

      this.evCache = []; // prevent invalid zooming (mouse leave + reenter "=" two events in here and thus zooming)

      window.requestAnimationFrame(() => this.draw(ev));
    });

    this.canvas.addEventListener("wheel", (ev) => {
      ev.preventDefault();

      this.debugInfo.textContent = `${ev.ctrlKey}`;
      factor = (ev.deltaY > 0) ? 0.9 : 1.1;
      scheduleScale();
    });

    async function addElement(offsetX, offsetY, items) {
      let added = false;
      let offset = 0;

      for (let item of items) {
        if (item.type == "text/uri-list" || item.type == "text/plain") {
          item.getAsString((data) => {
            let pos = this.pixelToWorld(offsetX + offset, offsetY + offset);
            this.objects.push(this.prepareObject({type: "image", x: pos.x, y: pos.y, image_source: data}));
            added = true;
            offset += 10;
          });
        } else {
          try {
            let file = item.getAsFile();

            let formData = new FormData();
            formData.append('file', file);
            formData.append('thing', JSON.stringify({
              fields: {
                'belongs-to': this.id,
              }
            }));

            let namespace = this.objectURL.split("/")[1];
            let req = new Request(`/${namespace}/blob`, {
              method: 'POST',
              body: formData,
            })
            let resp = await fetch(req);
            if (resp.status != 200) {
              console.error("could not upload", resp.status, await resp.text());
              break;
            }

            let data = await resp.json();
            if (!data['id']) {
              console.error("invalid data", data);
              break;
            }

            let pos = this.pixelToWorld(offsetX + offset, offsetY + offset);
            this.objects.push(this.prepareObject({type: "image", x: pos.x, y: pos.y, image_source: `/${namespace}/blob/${data['id']}/raw`}));
            added = true;
            offset += 10;
          } catch(err) {
            console.error(err, item);
          }
        }
      }
      if (added) {
        this.saveLocal();
        window.requestAnimationFrame(() => this.draw());
      }
    }

    this.canvas.addEventListener("drop", async (ev) => {
      ev.preventDefault();
      console.log("drop", ev);

      addElement.bind(this)(ev.offsetX, ev.offsetY, ev.dataTransfer.items);
    });

    this.canvas.addEventListener("dragover", (ev) => {
      ev.preventDefault();
      ev.dataTransfer.dropEffect = "copy";
      // const fileItems = [...ev.dataTransfer.items].filter(
      //   (item) => item.kind === "file",
      // );
      // if (fileItems.length > 0) {
      //   ev.preventDefault();
      //   if (fileItems.some((item) => item.type.startsWith("image/"))) {
      //     ev.dataTransfer.dropEffect = "copy";
      //   } else {
      //     ev.dataTransfer.dropEffect = "none";
      //   }
      // }
    });

    this.canvas.addEventListener("auxclick", (ev) => {
      ev.preventDefault();
    })

    document.addEventListener("paste", async(ev) => { // FIXME: correct parent?
      // still allow copy-paste in regular elements
      if (ev.target.nodeName == "INPUT" || ev.target.nodeName == "TEXTAREA") {
        return;
      }

      ev.preventDefault();
      console.log("paste", ev, this.action, this.lastEv, this);

      addElement.bind(this)(this.lastOffsetX, this.lastOffsetY, ev.clipboardData.items);
    });

    this.saveButton.addEventListener("click", async (ev) => {
      this.status.textContent = "⏳";
      await this.saveRemote();
      this.status.textContent = "";
    })

    this.undo.addEventListener("click", (_) => {
      let undone = this.objects.pop();
      if (undone) {
        this.redoObjects.push(undone);
        this.redo.disabled = "";

        this.saveLocal();
      }

      if (this.objects.length == 0) {
        this.undo.disabled = "disabled";
      }

      window.requestAnimationFrame(() => this.draw());
    });

    this.redo.addEventListener("click", (_) => {
      let redone = this.redoObjects.pop();
      if (redone) {
        this.objects.push(redone);
        this.undo.disabled = "";
        this.saveLocal();
      }

      if (this.redoObjects.length == 0) {
        this.redo.disabled = "disabled";
      }

      window.requestAnimationFrame(() => this.draw());
    });

    this.fullscreen.addEventListener("click", (_) => {
      if (document.fullscreenElement) {
        document.exitFullscreen();
        return;
      }

      this.canvas.parentElement.requestFullscreen().catch((err) => {
        console.error(`Error enabling fullscreen: ${err.message}`);
      });
    });

    this.currentObject = null;
    this.currentObjectId = null;
    this.editorEl = document.createElement("textarea");
    this.editorEl.id = "editor";
    this.editorEl.rows = "15";
    this.editorEl.disabled = "disabled";
    this.editorEl.addEventListener("input", debounce((ev) => {
      // TODO: support undo here as well?
      try {
        this.objects[this.currentObjectId] = this.prepareObject(JSON.parse(this.editorEl.value));
        window.requestAnimationFrame(() => this.draw());
        this.saveLocal();
      } catch (err) {
        console.error(err);
      }
    }, 50));
    this.steps.appendChild(this.editorEl);

    let objectListEl = document.createElement("ul");
    objectListEl.style = "list-style-type: none; padding: 0; margin: 0; max-width: 10em; word-wrap: break-word;";
    for (let idx in this.objects) {
      let obj = this.objects[idx];
      let objEl = document.createElement("li");
      objEl.dataset["idx"] = idx;
      objEl.style = "font: smaller monospace; padding-top: 0.5ex;";
      objEl.textContent = JSON.stringify(obj).slice(0, 200);
      objectListEl.appendChild(objEl);
    }
    objectListEl.addEventListener("click", (ev) => {
      this.currentObjectId = parseInt(ev.target.dataset["idx"]);
      this.currentObject = this.objects[this.currentObjectId];
      this.editorEl.textContent = JSON.stringify(this.currentObject, "", "  ");
      this.editorEl.disabled = "";
      this.editorEl.focus();
    });
    this.steps.appendChild(objectListEl);

    window.addEventListener("resize", () => this.resize());
  }

  resize() {
    this.canvas.width = window.innerWidth;
    this.canvas.height = window.innerHeight;
    window.requestAnimationFrame(() => this.draw());
  }

  moveBy(x, y) {
    if (!this.lastEv) {
      return;
    }

    let offsetX = this.lastEv.offsetX;
    let offsetY = this.lastEv.offsetY;
    if (!offsetX || !offsetY) {
      offsetX = this.lastEv.touches[0].clientX;
      offsetY = this.lastEv.touches[0].clientY;
    }

    this.pixelPos.offsetX -= offsetX - x;
    this.pixelPos.offsetY -= offsetY - y;

    this.worldPos.x -= offsetX - x;
    this.worldPos.y -= offsetY - y;

    this.action = null;
    this.lastEv = null;
  }

  pixelToWorld(x, y) {
    return {
      x: (x - (this.canvas.width/2 + this.pixelPos.offsetX))/this.scale,
      y: (y - (this.canvas.height/2 + this.pixelPos.offsetY))/this.scale,
    };
  }

  draw(ev = {offsetX: 0, offsetY: 0}) {
    this.context.clearRect(0, 0, this.canvas.width, this.canvas.height);

    let offsetX = 0;
    let offsetY = 0;
    if (this.lastEv && this.action == "move") {
      offsetX = this.lastEv.offsetX - ev.offsetX;
      offsetY = this.lastEv.offsetY - ev.offsetY;
      if (!this.lastEv.offsetX || !this.lastEv.offsetY) {
        offsetX = this.lastEv.touches[0].clientX - ev.offsetX;
        offsetY = this.lastEv.touches[0].clientY - ev.offsetY;
      }
    }

    this.context.save();
    this.context.translate(this.canvas.width/2 + this.pixelPos.offsetX - offsetX, this.canvas.height/2 + this.pixelPos.offsetY - offsetY);

    this.context.scale(this.scale, this.scale);

    this.context.save();
    this.context.fillStyle = "#777";
    this.context.beginPath();
    const dotSize = 1.3;
    const gridSize = 200;
    const maxWidth = Math.round(this.canvas.width / 2 / gridSize) * gridSize;
    const maxHeight = Math.round(this.canvas.height / 2 / gridSize) * gridSize;
    for (let x = -maxWidth; x <= maxWidth; x += gridSize) {
      for (let y = -maxHeight; y <= maxHeight; y += gridSize) {
        this.context.moveTo(x, y);
        let size = dotSize;
        if (x % 1000 == 0 && y % 1000 == 0) {
          size = 2;
        }
        this.context.ellipse(x, y, size, size, 0, 0, 360);   
      }
    }
    this.context.closePath();
    this.context.fill();
    this.context.restore();

    for (let obj of this.objects) {
      try {
        switch (obj.type) {
          case "rect":
            this.context.fillRect(obj.x, obj.y, obj.width, obj.height);
            break;
          case "path":
            this.context.save();
            this.context.lineWidth = 1 / obj.path.scale;
            this.context.stroke(obj.path);
            this.context.restore();
            break;
          case "image":
            obj.draw(this.context);
            break;
          case "text":
            this.context.save();
            if (obj.font) {
              this.context.font = obj.font;
            }
            this.context.fillText(obj.text, obj.x, obj.y);
            this.context.restore();
            break;
          default:
            console.error("unknown object type", obj.type);
        }
      } catch (err) {
        console.error("could not render object", err);
      }

      if (obj === this.currentObject) {
        this.context.save();
        this.context.strokeStyle = "blue";
        this.context.lineWidth = 1 / this.scale;
        if (this.currentObject.type == "text") {
          this.context.strokeRect(this.currentObject.x, this.currentObject.y - (this.currentObject.height || 10), this.currentObject.width || 10, this.currentObject.height || 10);
        } else {
          this.context.strokeRect(this.currentObject.x, this.currentObject.y, this.currentObject.width || 10, this.currentObject.height || 10);
        }
        this.context.restore();
      }
    }

    if (this.drawMode.value == "edit") {
      this.context.save();
      this.context.strokeStyle = "red";
      this.context.lineWidth = 1 / this.scale;
      if (this.currentObject.type == "text") {
        this.context.strokeRect(this.currentObject.x, this.currentObject.y - (this.currentObject.height || 10), this.currentObject.width || 10, this.currentObject.height || 10);
      } else {
        this.context.strokeRect(this.currentObject.x, this.currentObject.y, this.currentObject.width || 10, this.currentObject.height || 10);
      }
      this.context.restore();
    }

    if (this.action == "draw") {
      this.context.save();
      this.context.lineWidth = 1 / this.path.scale;
      this.context.stroke(this.path);
      this.context.restore();
    }

    if (this.action == "text") {
      this.context.save();
      if (this.textParameters[1].value) {
        this.context.font = this.textParameters[1].value;
      }
      let pos = this.pixelToWorld(ev.offsetX, ev.offsetY);
      this.context.fillText(this.textParameters[0].value, pos.x, pos.y);
      this.context.restore();
    }

    this.context.restore();

    let world = this.pixelToWorld(ev.offsetX, ev.offsetY);
    let text = `${Intl.NumberFormat().format(world.x)},${Intl.NumberFormat().format(world.y)}`;
    let textSize = this.context.measureText(text);
    this.context.fillText(text, this.canvas.width - textSize.width, this.canvas.height - textSize.actualBoundingBoxAscent);    
  }

  saveLocal() {
    localStorage.setItem(`objects-${this.id}`, JSON.stringify(this.objects));
  }

  async saveRemote() {
    let req = new Request(this.objectURL, {
      method: 'POST',
      body: JSON.stringify({
        'fields': {
          'objects': this.objects,
        },
      }),
      headers: {
        'Content-Type': 'application/json',
      }
    });

    let resp = await fetch(req);
    if (resp.status != 200) {
      throw new Error("could not save");
    }

    return resp;
  }

  async load() {
    let req = new Request(this.objectURL, {
      headers: {
        'Accept': 'application/json',
      }
    });

    let resp = await fetch(req);
    if (resp.status != 200) {
      throw new Error(`could not load: ${resp.status} ${resp.statusText}`);
    }

    let json = await resp.json();
    if (json["fields"]["objects"].length > 0) {
      this.objects = [];
      for (let obj of json["fields"]["objects"]) {
        this.objects.push(this.prepareObject(obj));
      }
    }

    window.requestAnimationFrame(() => this.draw());
  } 
}

function debounce(func, timeout = 300){
  let timer;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => { func.apply(this, args); }, timeout);
  };
}
