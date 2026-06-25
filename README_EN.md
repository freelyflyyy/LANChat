<div align="center">
<h1>LANChat</h1>

[English](README_EN.md) | [简体中文](README.md)

</div>

This project was originally created simply to better deal with final computer lab exams, so I wrote it in one night.

LANChat is a simple browser-based group chat for local networks. You only need to run the Go server on one computer, and other devices on the same local network can enter the chat room through a browser by visiting that computer's LAN IP address and port.

The project uses Go to provide HTTP and WebSocket services, while the frontend uses plain HTML, CSS, and JavaScript. Chat history is stored only in memory and will be cleared after the program exits. No database or account system is required.

Message, image, and file sending are currently implemented, which is already quite enough for a chat room. It may be updated from time to time in the future.

## Run Locally

Enter the project directory in your terminal and run:

```bash
go mod tidy
go run .
```

After the service starts, the terminal will print access addresses similar to the following:

```text
本机地址: http://127.0.0.1:8080
局域网地址: http://192.168.x.x:8080
```
