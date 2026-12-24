import { MyWebSocket } from './mywebsocket.js';

let calPort = null;
let evalPort = null;

let ws = null;

// 连接编号：每次连接建立 +1。服务端把每条连接当作一个独立节点，
// 断开即丢弃，所以训练任务只属于某一次连接；转发的消息都带上编号，
// 其他 worker 据此丢弃上一次连接遗留的消息。
let session = 0;
let connected = false;

onmessage = e =>{

    calPort = e.ports[0];
    evalPort = e.ports[1];

    calPort.onmessage = m =>{
        const data = m.data;

        // 已断开或来自旧连接的训练结果：服务端那边的节点已不存在，直接丢弃
        if(!connected || data.session !== session) return;

        if(data.type === 'migration') {
            ws.send({
                type: 'migration',
                data: data.data,   // { vec: Float64Array, fitness: number } → 自动走二进制帧
            });
        }

        else if(data.type === 'end') {
            ws.send({
                type: 'end',
                data: data.data, // { mean: Float64Array, covar: Float64Array, best: { vec: Float64Array, fitness: number } } → 自动走二进制帧
            });
        }
    };


    const url = e.data.wsUrl;
    const wsOptionalParams = e.data.wsOptionalParams;

    ws = new MyWebSocket(url, wsOptionalParams, wsHandler, {
        onOpen: () => {
            session++;
            connected = true;
        },
        onClose: () => {
            if(!connected) return; // 连接从未建立成功，没有需要作废的训练
            connected = false;

            // 断连即放弃当前训练；重连后服务端会当作新节点重新下发 eval_init / cma_init
            calPort.postMessage({type: 'reset', session});
        },
    });
};

function wsHandler(type, data) {
    if(type === 'cma_init') {
        calPort.postMessage({
            type: 'initialise',
            session,
            cmaInitialArgs: data.cmaInitialArgs,
            cmaTrainingParams: data.cmaTrainingParams,
        });
    }

    else if(type === 'eval_init') {
        evalPort.postMessage({
            type: 'initialise',
            session,
            evalCoreParams: data.coreParams,
            targetParams: data.targetParams,
        });
    }

    else if(type === 'inject') {
        calPort.postMessage({
            type: 'injection',
            session,
            outer: data.indv,
        });
    }
}
