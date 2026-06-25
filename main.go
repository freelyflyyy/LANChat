package main

import (
	"bufio"
	"crypto/sha1"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

//go:embed web/*
var webFiles embed.FS

const (
	listenAddress   = ":8080"
	maxPayloadBytes = 4 * 1024 * 1024
	maxImageBytes   = 1024 * 1024
	maxFileBytes    = 2 * 1024 * 1024
	maxHistoryCount = 100
)

var clientSerial uint64

type incomingMessage struct {
	Type     string `json:"type"`
	Nickname string `json:"nickname,omitempty"`
	Content  string `json:"content,omitempty"`
	Image    string `json:"image,omitempty"`
	FileName string `json:"fileName,omitempty"`
	FileType string `json:"fileType,omitempty"`
	FileData string `json:"fileData,omitempty"`
}

type outgoingMessage struct {
	Type     string            `json:"type"`
	ID       string            `json:"id,omitempty"`
	Nickname string            `json:"nickname,omitempty"`
	Content  string            `json:"content,omitempty"`
	Image    string            `json:"image,omitempty"`
	FileName string            `json:"fileName,omitempty"`
	FileType string            `json:"fileType,omitempty"`
	FileData string            `json:"fileData,omitempty"`
	Time     string            `json:"time,omitempty"`
	Online   int               `json:"online"`
	Messages []outgoingMessage `json:"messages,omitempty"`
}

type hub struct {
	clients    map[*client]bool
	register   chan *client
	unregister chan *client
	broadcast  chan outgoingMessage
	history    []outgoingMessage
}

type client struct {
	id       string
	nickname string
	conn     net.Conn
	reader   *bufio.Reader
	send     chan []byte
	hub      *hub
	writeMu  sync.Mutex
	joined   bool
}

func newHub() *hub {
	return &hub{
		clients:    make(map[*client]bool),
		register:   make(chan *client),
		unregister: make(chan *client),
		broadcast:  make(chan outgoingMessage, 64),
		history:    make([]outgoingMessage, 0, maxHistoryCount),
	}
}

func (h *hub) run() {
	for {
		select {
		case c := <-h.register:
			h.clients[c] = true

			c.sendJSON(outgoingMessage{
				Type:   "welcome",
				ID:     c.id,
				Online: len(h.clients),
			})

			c.sendJSON(outgoingMessage{
				Type:     "history",
				Online:   len(h.clients),
				Messages: append([]outgoingMessage(nil), h.history...),
			})

			h.sendToAll(outgoingMessage{
				Type:    "system",
				Content: fmt.Sprintf("%s 加入聊天室", c.nickname),
				Time:    clockText(),
			}, true)

		case c := <-h.unregister:
			if !h.clients[c] {
				continue
			}

			delete(h.clients, c)
			close(c.send)
			_ = c.conn.Close()

			h.sendToAll(outgoingMessage{
				Type:    "system",
				Content: fmt.Sprintf("%s 离开聊天室", c.nickname),
				Time:    clockText(),
			}, true)

		case msg := <-h.broadcast:
			h.sendToAll(msg, true)
		}
	}
}

func (h *hub) sendToAll(msg outgoingMessage, saveHistory bool) {
	msg.Online = len(h.clients)

	if saveHistory && (msg.Type == "chat" || msg.Type == "system") {
		h.history = append(h.history, msg)
		if len(h.history) > maxHistoryCount {
			h.history = h.history[len(h.history)-maxHistoryCount:]
		}
	}

	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("json marshal failed: %v", err)
		return
	}

	for c := range h.clients {
		select {
		case c.send <- data:
		default:
			delete(h.clients, c)
			close(c.send)
			_ = c.conn.Close()
		}
	}
}

func (c *client) sendJSON(msg outgoingMessage) {
	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("json marshal failed: %v", err)
		return
	}

	select {
	case c.send <- data:
	default:
		_ = c.conn.Close()
	}
}

func (c *client) readLoop() {
	defer func() {
		if c.joined {
			c.hub.unregister <- c
			return
		}

		_ = c.conn.Close()
		close(c.send)
	}()

	for {
		opcode, payload, err := readWebSocketFrame(c.reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !strings.Contains(err.Error(), "use of closed network connection") {
				log.Printf("read websocket frame failed: %v", err)
			}
			return
		}

		switch opcode {
		case 0x1:
			c.handleTextMessage(payload)
		case 0x8:
			return
		case 0x9:
			c.writeFrame(0xA, payload)
		}
	}
}

func (c *client) handleTextMessage(payload []byte) {
	var msg incomingMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		return
	}

	switch msg.Type {
	case "join":
		if c.joined {
			return
		}

		c.nickname = cleanNickname(msg.Nickname)
		c.joined = true
		c.hub.register <- c

	case "chat":
		if !c.joined {
			return
		}

		content := cleanContent(msg.Content)
		image := cleanImageData(msg.Image)
		fileName, fileType, fileData := cleanFile(msg.FileName, msg.FileType, msg.FileData)
		if content == "" && image == "" && fileData == "" {
			return
		}

		c.hub.broadcast <- outgoingMessage{
			Type:     "chat",
			ID:       c.id,
			Nickname: c.nickname,
			Content:  content,
			Image:    image,
			FileName: fileName,
			FileType: fileType,
			FileData: fileData,
			Time:     clockText(),
		}
	}
}

func (c *client) writeLoop() {
	for payload := range c.send {
		if err := c.writeFrame(0x1, payload); err != nil {
			_ = c.conn.Close()
			return
		}
	}
}

func (c *client) writeFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return writeWebSocketFrame(c.conn, opcode, payload)
}

func websocketHandler(h *hub) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !validWebSocketRequest(r) {
			http.Error(w, "bad websocket request", http.StatusBadRequest)
			return
		}

		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "websocket is not supported", http.StatusInternalServerError)
			return
		}

		conn, rw, err := hijacker.Hijack()
		if err != nil {
			log.Printf("hijack failed: %v", err)
			return
		}

		acceptKey := websocketAcceptKey(r.Header.Get("Sec-WebSocket-Key"))
		response := "HTTP/1.1 101 Switching Protocols\r\n" +
			"Upgrade: websocket\r\n" +
			"Connection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + acceptKey + "\r\n\r\n"

		if _, err := rw.WriteString(response); err != nil {
			_ = conn.Close()
			return
		}
		if err := rw.Flush(); err != nil {
			_ = conn.Close()
			return
		}

		c := &client{
			id:     fmt.Sprintf("%d", atomic.AddUint64(&clientSerial, 1)),
			conn:   conn,
			reader: rw.Reader,
			send:   make(chan []byte, 32),
			hub:    h,
		}

		go c.writeLoop()
		c.readLoop()
	}
}

func validWebSocketRequest(r *http.Request) bool {
	return r.Method == http.MethodGet &&
		strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") &&
		r.Header.Get("Sec-WebSocket-Key") != ""
}

func websocketAcceptKey(key string) string {
	const magicGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	sum := sha1.Sum([]byte(key + magicGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func readWebSocketFrame(r *bufio.Reader) (byte, []byte, error) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, nil, err
	}

	opcode := header[0] & 0x0F
	masked := header[1]&0x80 != 0
	payloadLen := uint64(header[1] & 0x7F)

	switch payloadLen {
	case 126:
		extended := make([]byte, 2)
		if _, err := io.ReadFull(r, extended); err != nil {
			return 0, nil, err
		}
		payloadLen = uint64(binary.BigEndian.Uint16(extended))
	case 127:
		extended := make([]byte, 8)
		if _, err := io.ReadFull(r, extended); err != nil {
			return 0, nil, err
		}
		payloadLen = binary.BigEndian.Uint64(extended)
	}

	if payloadLen > maxPayloadBytes {
		return 0, nil, fmt.Errorf("websocket payload too large")
	}

	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(r, maskKey[:]); err != nil {
			return 0, nil, err
		}
	}

	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}

	if masked {
		for i := range payload {
			payload[i] ^= maskKey[i%4]
		}
	}

	if opcode == 0x1 && !utf8.Valid(payload) {
		return 0, nil, fmt.Errorf("invalid text frame")
	}

	return opcode, payload, nil
}

func writeWebSocketFrame(w io.Writer, opcode byte, payload []byte) error {
	header := []byte{0x80 | (opcode & 0x0F)}
	payloadLen := len(payload)

	switch {
	case payloadLen < 126:
		header = append(header, byte(payloadLen))
	case payloadLen <= 65535:
		header = append(header, 126, byte(payloadLen>>8), byte(payloadLen))
	default:
		header = append(header, 127)
		extended := make([]byte, 8)
		binary.BigEndian.PutUint64(extended, uint64(payloadLen))
		header = append(header, extended...)
	}

	if _, err := w.Write(header); err != nil {
		return err
	}

	_, err := w.Write(payload)
	return err
}

func cleanNickname(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "游客"
	}

	return limitRunes(value, 20)
}

func cleanContent(value string) string {
	return limitRunes(strings.TrimSpace(value), 1000)
}

func cleanImageData(value string) string {
	if value == "" || len(value) > maxPayloadBytes {
		return ""
	}

	separator := strings.IndexByte(value, ',')
	if separator < 0 {
		return ""
	}

	header := value[:separator]
	mimeType := ""
	switch header {
	case "data:image/jpeg;base64":
		mimeType = "image/jpeg"
	case "data:image/png;base64":
		mimeType = "image/png"
	case "data:image/webp;base64":
		mimeType = "image/webp"
	default:
		return ""
	}

	decoded, err := base64.StdEncoding.DecodeString(value[separator+1:])
	if err != nil || len(decoded) == 0 || len(decoded) > maxImageBytes {
		return ""
	}

	if http.DetectContentType(decoded) != mimeType {
		return ""
	}

	return value
}

func cleanFile(name, fileType, data string) (string, string, string) {
	name = limitRunes(strings.TrimSpace(name), 100)
	fileType = limitRunes(strings.TrimSpace(fileType), 100)
	if name == "" || data == "" || len(data) > maxPayloadBytes {
		return "", "", ""
	}

	separator := strings.Index(data, ";base64,")
	if !strings.HasPrefix(data, "data:") || separator < 5 || separator > 150 {
		return "", "", ""
	}
	if strings.ContainsAny(data[:separator], "\r\n") {
		return "", "", ""
	}

	decoded, err := base64.StdEncoding.DecodeString(data[separator+8:])
	if err != nil || len(decoded) == 0 || len(decoded) > maxFileBytes {
		return "", "", ""
	}

	if fileType == "" {
		fileType = "application/octet-stream"
	}
	return name, fileType, data
}

func limitRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}

func clockText() string {
	return time.Now().Format("15:04")
}

func localIPv4Addresses() []string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}

	var result []string
	for _, item := range interfaces {
		if item.Flags&net.FlagUp == 0 || item.Flags&net.FlagLoopback != 0 {
			continue
		}

		addresses, err := item.Addrs()
		if err != nil {
			continue
		}

		for _, address := range addresses {
			ipNet, ok := address.(*net.IPNet)
			if !ok {
				continue
			}

			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() {
				continue
			}

			result = append(result, ip.String())
		}
	}

	return result
}

func printAccessAddresses() {
	fmt.Println("LANChat 已启动")
	fmt.Println("本机地址: http://127.0.0.1:8080")

	addresses := localIPv4Addresses()
	if len(addresses) == 0 {
		fmt.Println("局域网地址: 未找到可用的局域网 IPv4 地址")
		return
	}

	for _, ip := range addresses {
		fmt.Printf("局域网地址: http://%s:8080\n", ip)
	}
}

func main() {
	webRoot, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatalf("加载前端文件失败: %v", err)
	}

	room := newHub()
	go room.run()

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", websocketHandler(room))
	mux.Handle("/", http.FileServer(http.FS(webRoot)))

	printAccessAddresses()
	if err := http.ListenAndServe(listenAddress, mux); err != nil {
		log.Fatalf("服务已停止: %v", err)
	}
}
