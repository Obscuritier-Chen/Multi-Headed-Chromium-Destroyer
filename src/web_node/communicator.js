import { MyWebSocket } from './mywebsocket.js';

let calPort = null;
let evalPort = null;

let ws = null;

onmessage = e =>{

    calPort = e.ports[0];
    evalPort = e.ports[1];

    calPort.onmessage = m =>{
        const data = m.data;

        if(data.type === 'migration') {
            ws.send({
                type: 'migration',
                indv: data.data,   // { vec: Float64Array, fitness: number } → 自动走二进制帧
            });
        }

        else if(data.type === 'end') {
            ws.send({
                type: 'training_completed',
                result: data.data, // { mean: Float64Array, covarFlat: Float64Array } → 自动走二进制帧
            });
        }
    };


    const url = e.data.wsUrl;
    const wsOptionalParams = e.data.wsOptionalParams;

    ws = new MyWebSocket(url, wsOptionalParams, wsHandler);
};

function wsHandler(type, data) {
    if(type === 'cma_init') {
        calPort.postMessage({
            type: 'initialise', 
            cmaInitialArgs: data.initialParams, 
            cmaTrainingParams: data.trainingParams
        });
    }

    else if(type === 'eval_init') {
        evalPort.postMessage({
            type: 'initialise',
            evalCoreParams: data.coreParams,
            targetParams: data.targetParams,
        });
    }

    else if(type === 'inject') {
        calPort.postMessage({
            type: 'injection',
            outer: data.indv,
        });
    }
}
