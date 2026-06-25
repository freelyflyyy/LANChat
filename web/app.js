const joinView = document.querySelector("#join-view");
const chatView = document.querySelector("#chat-view");
const joinForm = document.querySelector("#join-form");
const nicknameInput = document.querySelector("#nickname");
const joinError = document.querySelector("#join-error");
const connectionText = document.querySelector("#connection-text");
const onlineCount = document.querySelector("#online-count");
const messagesEl = document.querySelector("#messages");
const messageForm = document.querySelector("#message-form");
const messageInput = document.querySelector("#message-input");
const composerAction = document.querySelector("#composer-action");
const composerPlusIcon = document.querySelector("#composer-plus-icon");
const composerSendLabel = document.querySelector("#composer-send-label");
const attachmentSheet = document.querySelector("#attachment-sheet");
const cameraInput = document.querySelector("#camera-input");
const imageInput = document.querySelector("#image-input");
const fileInput = document.querySelector("#file-input");
const cameraOption = document.querySelector("#camera-option");
const imageOption = document.querySelector("#image-option");
const fileOption = document.querySelector("#file-option");
const uploadStatus = document.querySelector("#upload-status");

let socket = null;
let nickname = "";
let clientId = "";
let connected = false;
let imageBusy = false;

joinForm.addEventListener("submit", (event) => {
  event.preventDefault();

  const value = nicknameInput.value.trim();
  if (!value) {
    joinError.textContent = "请先输入昵称";
    nicknameInput.focus();
    return;
  }

  nickname = value.slice(0, 20);
  joinError.textContent = "";
  openChat();
});

messageForm.addEventListener("submit", (event) => {
  event.preventDefault();

  const content = messageInput.value.trim();
  if (!content) {
    toggleAttachmentSheet();
    return;
  }

  if (!socket || socket.readyState !== WebSocket.OPEN) {
    return;
  }

  socket.send(
    JSON.stringify({
      type: "chat",
      nickname,
      content,
    }),
  );

  messageInput.value = "";
  updateComposerAction();
  closeAttachmentSheet();
  messageInput.focus();
});

messageInput.addEventListener("input", () => {
  updateComposerAction();
  if (messageInput.value.trim()) {
    closeAttachmentSheet();
  }
});

cameraOption.addEventListener("click", () => cameraInput.click());
imageOption.addEventListener("click", () => imageInput.click());
fileOption.addEventListener("click", () => fileInput.click());
cameraInput.addEventListener("change", () => handleImageSelection(cameraInput));
imageInput.addEventListener("change", () => handleImageSelection(imageInput));
fileInput.addEventListener("change", () => handleFileSelection(fileInput));
messagesEl.addEventListener("click", closeAttachmentSheet);

window.addEventListener("beforeunload", () => {
  if (socket && socket.readyState === WebSocket.OPEN) {
    socket.close();
  }
});

function openChat() {
  joinView.classList.add("hidden");
  chatView.classList.remove("hidden");
  connectionText.textContent = "正在连接";
  setFormEnabled(false);

  const scheme = location.protocol === "https:" ? "wss" : "ws";
  const wsUrl = `${scheme}://${location.host}/ws`;
  socket = new WebSocket(wsUrl);

  socket.addEventListener("open", () => {
    connected = true;
    connectionText.textContent = `昵称：${nickname}`;
    setFormEnabled(true);
    socket.send(
      JSON.stringify({
        type: "join",
        nickname,
      }),
    );
    messageInput.focus();
  });

  socket.addEventListener("message", (event) => {
    let message;
    try {
      message = JSON.parse(event.data);
    } catch {
      return;
    }

    handleServerMessage(message);
  });

  socket.addEventListener("close", () => {
    connected = false;
    setFormEnabled(false);
    connectionText.textContent = "连接已断开";
    renderSystemMessage("连接已断开，刷新页面可重新进入");
  });

  socket.addEventListener("error", () => {
    connectionText.textContent = "连接失败";
  });
}

function handleServerMessage(message) {
  if (typeof message.online === "number") {
    onlineCount.textContent = String(message.online);
  }

  if (message.type === "welcome") {
    clientId = message.id || "";
    return;
  }

  if (message.type === "history") {
    messagesEl.innerHTML = "";
    (message.messages || []).forEach(renderMessage);
    scrollToBottom();
    return;
  }

  renderMessage(message);
}

function renderMessage(message) {
  if (message.type === "system") {
    renderSystemMessage(message.content);
    return;
  }

  if (message.type !== "chat") {
    return;
  }

  const item = document.createElement("div");
  const isSelf = message.id && message.id === clientId;
  item.className = `message ${isSelf ? "self" : "other"}`;

  const bubble = document.createElement("div");
  bubble.className = "bubble";

  const meta = document.createElement("div");
  meta.className = "meta";

  const name = document.createElement("span");
  name.textContent = isSelf ? "我" : message.nickname || "游客";

  const time = document.createElement("span");
  time.textContent = message.time || "";

  meta.append(name, time);

  const content = document.createElement("div");
  if (message.content) {
    content.className = "content";
    content.textContent = message.content;
    bubble.append(meta, content);
  } else {
    bubble.appendChild(meta);
  }

  if (message.image) {
    const image = document.createElement("img");
    image.className = "message-image";
    image.src = message.image;
    image.alt = `${isSelf ? "我" : message.nickname || "游客"}发送的图片`;
    image.loading = "lazy";
    bubble.appendChild(image);
  }

  if (message.fileData && message.fileName) {
    const file = document.createElement("a");
    file.className = "file-message";
    file.href = message.fileData;
    file.download = message.fileName;

    const mark = document.createElement("span");
    mark.className = "file-mark";
    mark.textContent = "文件";

    const fileName = document.createElement("span");
    fileName.className = "file-name";
    fileName.textContent = message.fileName;

    file.append(mark, fileName);
    bubble.appendChild(file);
  }

  item.appendChild(bubble);
  messagesEl.appendChild(item);
  scrollToBottom();
}

function renderSystemMessage(content) {
  if (!content) {
    return;
  }

  const item = document.createElement("div");
  item.className = "system-message";

  const text = document.createElement("span");
  text.textContent = content;

  item.appendChild(text);
  messagesEl.appendChild(item);
  scrollToBottom();
}

function setFormEnabled(enabled) {
  const disabled = !enabled || imageBusy;
  messageInput.disabled = disabled;
  composerAction.disabled = disabled;
  cameraOption.disabled = disabled;
  imageOption.disabled = disabled;
  fileOption.disabled = disabled;
}

function scrollToBottom() {
  messagesEl.scrollTop = messagesEl.scrollHeight;
}

async function handleImageSelection(input) {
  const file = input.files && input.files[0];
  input.value = "";
  if (!file) {
    return;
  }

  if (!file.type.startsWith("image/")) {
    showUploadStatus("请选择图片文件", true);
    return;
  }

  if (file.size > 15 * 1024 * 1024) {
    showUploadStatus("图片太大，请选择 15MB 以内的图片", true);
    return;
  }

  if (!socket || socket.readyState !== WebSocket.OPEN) {
    showUploadStatus("连接已断开，暂时不能发送图片", true);
    return;
  }

  imageBusy = true;
  closeAttachmentSheet();
  setFormEnabled(connected);
  showUploadStatus("正在处理图片…");

  try {
    const image = await compressImage(file);
    socket.send(
      JSON.stringify({
        type: "chat",
        nickname,
        image,
      }),
    );
    showUploadStatus("图片已发送");
    window.setTimeout(() => showUploadStatus(""), 1500);
  } catch (error) {
    showUploadStatus(error.message || "图片处理失败", true);
  } finally {
    imageBusy = false;
    setFormEnabled(connected);
  }
}

async function handleFileSelection(input) {
  const file = input.files && input.files[0];
  input.value = "";
  if (!file) {
    return;
  }

  if (file.size > 2 * 1024 * 1024) {
    showUploadStatus("文件太大，请选择 2MB 以内的文件", true);
    return;
  }

  if (!socket || socket.readyState !== WebSocket.OPEN) {
    showUploadStatus("连接已断开，暂时不能发送文件", true);
    return;
  }

  imageBusy = true;
  closeAttachmentSheet();
  setFormEnabled(connected);
  showUploadStatus("正在处理文件…");

  try {
    const fileData = await blobToDataURL(file);
    socket.send(
      JSON.stringify({
        type: "chat",
        nickname,
        fileName: file.name,
        fileType: file.type || "application/octet-stream",
        fileData,
      }),
    );
    showUploadStatus("文件已发送");
    window.setTimeout(() => showUploadStatus(""), 1500);
  } catch (error) {
    showUploadStatus(error.message || "文件处理失败", true);
  } finally {
    imageBusy = false;
    setFormEnabled(connected);
  }
}

async function compressImage(file) {
  const source = await loadImage(file);
  const maxSide = 1280;
  const scale = Math.min(1, maxSide / Math.max(source.naturalWidth, source.naturalHeight));
  const width = Math.max(1, Math.round(source.naturalWidth * scale));
  const height = Math.max(1, Math.round(source.naturalHeight * scale));
  const canvas = document.createElement("canvas");
  canvas.width = width;
  canvas.height = height;

  const context = canvas.getContext("2d");
  if (!context) {
    throw new Error("当前浏览器无法处理图片");
  }
  context.drawImage(source, 0, 0, width, height);

  let quality = 0.82;
  let blob = await canvasToBlob(canvas, quality);
  while (blob.size > 900 * 1024 && quality > 0.46) {
    quality -= 0.08;
    blob = await canvasToBlob(canvas, quality);
  }

  if (blob.size > 1024 * 1024) {
    throw new Error("图片处理后仍然太大，请换一张图片");
  }

  return blobToDataURL(blob);
}

function loadImage(file) {
  return new Promise((resolve, reject) => {
    const url = URL.createObjectURL(file);
    const image = new Image();
    image.onload = () => {
      URL.revokeObjectURL(url);
      resolve(image);
    };
    image.onerror = () => {
      URL.revokeObjectURL(url);
      reject(new Error("无法读取这张图片"));
    };
    image.src = url;
  });
}

function canvasToBlob(canvas, quality) {
  return new Promise((resolve, reject) => {
    canvas.toBlob(
      (blob) => (blob ? resolve(blob) : reject(new Error("图片压缩失败"))),
      "image/jpeg",
      quality,
    );
  });
}

function blobToDataURL(blob) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result);
    reader.onerror = () => reject(new Error("图片读取失败"));
    reader.readAsDataURL(blob);
  });
}

function showUploadStatus(message, isError = false) {
  uploadStatus.textContent = message;
  uploadStatus.classList.toggle("visible", Boolean(message));
  uploadStatus.classList.toggle("error", isError);
}

function updateComposerAction() {
  const hasText = Boolean(messageInput.value.trim());
  composerAction.classList.toggle("plus", !hasText);
  composerPlusIcon.classList.toggle("hidden", hasText);
  composerSendLabel.classList.toggle("hidden", !hasText);
  composerAction.setAttribute("aria-label", hasText ? "发送消息" : "添加附件");
  composerAction.title = hasText ? "发送消息" : "添加附件";
}

function toggleAttachmentSheet() {
  const isOpen = attachmentSheet.classList.toggle("open");
  attachmentSheet.setAttribute("aria-hidden", String(!isOpen));
}

function closeAttachmentSheet() {
  attachmentSheet.classList.remove("open");
  attachmentSheet.setAttribute("aria-hidden", "true");
}
