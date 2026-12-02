import { encodeMessage, decodeMessage } from './ws_codec.js';

export class MyWebSocket {
    constructor(url, options = {}, handler) {
        this.url = url;
        this.heartbeatInterval = options.heartbeatInterval || 30000; // 30秒心跳
        this.reconnectDelay = options.reconnectDelay || 2000;        // 初始重连延迟
        this.maxReconnectDelay = 30000;                              // 最大重连延迟
        this.currentDelay = this.reconnectDelay;
        this.ws = null;
        this.heartbeatTimer = null;
        this.isManualClose = false;
        this.handler = handler;

        this.connect();
    }

    connect() {
        this.ws = new WebSocket(this.url);
        this.ws.binaryType = 'arraybuffer'; // 二进制帧直接作为 ArrayBuffer 接收

        this.ws.onopen = () => {
            console.log('websocket connected');
            this.currentDelay = this.reconnectDelay; // 重置退避时间
            this.startHeartbeat();

            this.send({type: 'hello', msg: 'the browser end is ready'});
        };

        this.ws.onmessage = (e) => {
            if (e.data === 'PONG') return; // 过滤心跳响应

            let data;
            try {
                data = decodeMessage(e.data);
            } catch(err) {
                console.error('failed to decode websocket message:', err);
                return;
            }

            this.handler(data.type, data.data);
        };

        this.ws.onclose = () => {
            this.stopHeartbeat();
            if (!this.isManualClose) {
                this.scheduleReconnect();
            }
        };

        this.ws.onerror = () => {
            this.ws.close(); // 确保触发 onclose 走统一重连逻辑
        };
    }

    send(data) {
        if (this.ws && this.ws.readyState === WebSocket.OPEN) {
            this.ws.send(encodeMessage(data));
        }
        else {
            console.warn('connection is not ready');
        }
    }

    startHeartbeat() {
        this.heartbeatTimer = setInterval(() => {
            this.send('PING');
        }, this.heartbeatInterval);
    }

    stopHeartbeat() {
        clearInterval(this.heartbeatTimer);
    }

    scheduleReconnect() {
        setTimeout(() => {
            console.log(`reconnecting... (${this.currentDelay}ms)`);
            this.connect();
            // 指数退避，防止服务端宕机时产生重连风暴
            this.currentDelay = Math.min(this.currentDelay * 2, this.maxReconnectDelay);
        }, this.currentDelay);
    }

    close() {
        this.isManualClose = true;
        this.stopHeartbeat();
        if (this.ws) this.ws.close(1000, 'Client manual close');
    }
}