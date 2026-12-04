import init, { CmaEsState } from '/src/computing/evo_rs.js';

const wasmReady = init();

let isRunning = false;

let webPort = null;
let evalPort = null;
onmessage = e =>{
    webPort = e.ports[0];
    evalPort = e.ports[1];

    webPort.onmessage = m =>{
        const data = m.data;

        if(data.type === 'initialise') {
            if(isRunning) return;

            isRunning = true;

            const cmaInitialArgs = data.cmaInitialArgs;
            const cmaTrainingParams = data.cmaTrainingParams;

            // 在评估端 ready 之前不开始训练；消息在端口上排队，监听器可以稍后注册
            const ready = waitForEvaluatorReady(evalPort);
            wasmReady
                .then(() => {
                    initialiseCma(cmaInitialArgs);
                    return startTrainingLoop(cmaTrainingParams, ready);
                })
                .catch(fatal)
                .finally(() => { isRunning = false; });
        }

        else if(data.type === 'injection') {
            inject(data.outer);
        }
    };
};

function requestEval(port, payload)
{
    return new Promise((resolve) =>{
        const handler = (e) => {
            if(e.data.type === 'result') {
                port.removeEventListener('message', handler);
                resolve(e.data.fitnesses);
            }
        }

        port.addEventListener('message', handler);
        port.start();
        port.postMessage(payload);
    })
}

const CMA_PARAMS = [
  { name: 'dim',    check: isUint },
  { name: 'sigma',  check: isNum },
  { name: 'm',      check: isF64 },   // Float64Array，长度必须等于 dim
  { name: 'seed',   check: isUint },
  { name: 'migK',   check: isUint },
];

let cma = null;
let dim = 0;
function initialiseCma(cmaInitialArgs)
{
    const known = new Set(CMA_PARAMS.map(p => p.name));
    for(const key of Object.keys(cmaInitialArgs)) {
        if(!known.has(key)) throw new Error(`unknown field: ${key}`);
    }

    const args = CMA_PARAMS.map(({name, check}) => {
        if(! (name in cmaInitialArgs)) throw new Error(`missing field: ${name}`);
        if(!check(cmaInitialArgs[name])) throw new Error(`missmatched type in field:${name}`);
        
        return cmaInitialArgs[name];
    });

    if(cmaInitialArgs.m.length !== cmaInitialArgs.dim) throw new Error(`missmatched dim between m and dim`);

    dim = cmaInitialArgs.dim;

    cma = new CmaEsState(...args);
}

// 等待评估端发来 {type: 'ready'}，之后才能发送评估请求
function waitForEvaluatorReady(port)
{
    return new Promise((resolve) => {
        const handler = (e) => {
            if(e.data.type === 'ready') {
                port.removeEventListener('message', handler);
                resolve();
            }
        }

        port.addEventListener('message', handler);
        port.start();
    })
}

async function startTrainingLoop(cmaTrainingParams, ready)
{
    if(cma === null) throw new Error('cma is not initialised');

    await ready;

    if(! ('maxGen' in cmaTrainingParams)) throw new Error(`missing param: maxGen`);
    if(! ('tMig' in cmaTrainingParams)) throw new Error(`missing param: tMig`);

    if(!isUint(cmaTrainingParams.maxGen)) throw new Error('missmatched type in param: maxGen');
    if(!isUint(cmaTrainingParams.tMig)) throw new Error('missmatched type in param: tMig');

    const MAX_GEN = cmaTrainingParams.maxGen;
    const T_MIG = cmaTrainingParams.tMig;

    for(let g=1; g<=MAX_GEN; g++)
    {
        await train();

        if(g % T_MIG == 0)
        {
            const best = cma.export_best_indv();

            webPort.postMessage({type: 'migration', data: {vec: best.slice(0, dim), fitness: best[dim]}});
        }
    }

    const mean = cma.export_mean();
    const covarFlat = cma.export_covar();

    webPort.postMessage({type: 'end', data: {mean, covarFlat}});
}

async function train()
{
    const flat = cma.ask();
    const lambda = flat.length / dim;

    const fitnesses = await requestEval(evalPort, {
        type: 'evaluation',
        evalCoreParams: {
            flat,
            lambda,
        }
    });

    // 适应度数量不对时直接报错，避免 tell 里出现错位
    if(!isF64(fitnesses) || fitnesses.length !== lambda) {
        throw new Error(`invalid fitnesses from evaluator: expected Float64Array(${lambda})`);
    }

    cma.tell(fitnesses);
}

function inject(outer)
{
    // 外部迁移个体不可信：任何不合法的输入都直接丢弃，不抛异常
    if(cma === null) return;
    if(outer === null || typeof outer !== 'object') return;

    if(! ('vec' in outer)) return;
    if(! ('fitness' in outer)) return;

    if(!isF64(outer.vec) || outer.vec.length !== dim) return;   // 长度不符会让 wasm 内部 panic
    if(!isNum(outer.fitness)) return;

    cma.inject(outer.vec, outer.fitness);
}


// 致命错误：以"未捕获异常"的方式上报，使浏览器 Worker 触发 error 事件（主线程 worker.onerror 可收到），
// Node 的 worker_threads 中则等同于未捕获异常使线程退出。
// reportError 不会中断当前执行，因此用它代替直接 throw（那样会落在 Promise 拒绝里）。
const fatal = typeof reportError === 'function'
    ? err => reportError(err)
    : err => setTimeout(() => { throw err; }, 0);

function isUint(v) { return Number.isInteger(v) && v >= 0; }
function isNum(v)  { return Number.isFinite(v); }
function isF64(v)  { return v instanceof Float64Array; }