// WebSocket 混合消息编解码器：
// - 不含二进制视图（如 Float64Array / Uint8Array）的对象 → 直接 JSON.stringify（走 WS 文本帧）
// - 含有 TypedArray 的对象 → 抽离二进制并打包成单个 ArrayBuffer（走 WS 二进制帧）
//
// 二进制帧格式（小端序，每个二进制块按自身元素大小对齐，最高 8 字节）：
//   [ 4B uint32 LE: JSON 头字节数 H ]
//   [ HB UTF-8: JSON 头（原 TypedArray 位置替换为 { __bin: idx, dtype, len }）]
//   [ Padding: 补齐到 8 字节整数倍偏移 ]
//   [ 依次拼接的二进制块（每个块起始偏移按 8 字节对齐）]

const textEncoder = new TextEncoder();
const textDecoder = new TextDecoder();

const DTYPE_TO_CTOR = {
    f64: Float64Array,
    f32: Float32Array,
    u8:  Uint8Array,
    u32: Uint32Array,
    i32: Int32Array,
};

function getDtype(view) {
    if (view instanceof Float64Array) return 'f64';
    if (view instanceof Float32Array) return 'f32';
    if (view instanceof Uint8Array)   return 'u8';
    if (view instanceof Uint32Array)  return 'u32';
    if (view instanceof Int32Array)   return 'i32';
    return null;
}

function align8(n) {
    return (n + 7) & ~7;
}

function isBinPlaceholder(v) {
    return (
        v !== null &&
        typeof v === 'object' &&
        typeof v.__bin === 'number' &&
        typeof v.dtype === 'string' &&
        typeof v.len === 'number'
    );
}

/**
 * 将业务数据编码为可传给 WebSocket.send() 的 string 或 ArrayBuffer。
 */
export function encodeMessage(payload) {
    if (typeof payload === 'string' || payload instanceof ArrayBuffer) {
        return payload;
    }

    const chunks = [];

    const transformed = (function replace(val) {
        if (ArrayBuffer.isView(val)) {
            const dtype = getDtype(val);
            if (!dtype) {
                throw new Error(`Unsupported TypedArray: ${val.constructor.name}`);
            }
            const idx = chunks.length;
            chunks.push(new Uint8Array(val.buffer, val.byteOffset, val.byteLength));
            return { __bin: idx, dtype, len: val.length };
        }
        if (Array.isArray(val)) {
            return val.map(replace);
        }
        if (val !== null && typeof val === 'object') {
            const out = {};
            for (const [k, v] of Object.entries(val)) {
                out[k] = replace(v);
            }
            return out;
        }
        return val;
    })(payload);

    // 没有二进制字段时保持纯 JSON 文本帧
    if (chunks.length === 0) {
        return JSON.stringify(transformed);
    }

    const headerBytes = textEncoder.encode(JSON.stringify(transformed));
    let offset = align8(4 + headerBytes.byteLength);

    const offsets = [];
    for (const chunk of chunks) {
        offset = align8(offset);
        offsets.push(offset);
        offset += chunk.byteLength;
    }

    const buffer = new ArrayBuffer(offset);
    const view = new DataView(buffer);
    const bytes = new Uint8Array(buffer);

    view.setUint32(0, headerBytes.byteLength, true);
    bytes.set(headerBytes, 4);

    for (let i = 0; i < chunks.length; i++) {
        bytes.set(chunks[i], offsets[i]);
    }

    return buffer;
}

/**
 * 将 WebSocket 收到的 string 或 ArrayBuffer 解码回原始对象（TypedArray 零拷贝还原为视图）。
 */
export function decodeMessage(raw) {
    if (typeof raw === 'string') {
        return JSON.parse(raw);
    }

    // 兼容 Node.js ws 库可能传入的 Buffer / Uint8Array
    let buffer;
    let baseOffset = 0;
    if (raw instanceof ArrayBuffer) {
        buffer = raw;
    } else if (ArrayBuffer.isView(raw)) {
        buffer = raw.buffer;
        baseOffset = raw.byteOffset;
    } else {
        throw new Error('Unsupported WebSocket message payload type');
    }

    const view = new DataView(buffer, baseOffset);
    const headerLen = view.getUint32(0, true);
    const headerBytes = new Uint8Array(buffer, baseOffset + 4, headerLen);
    const header = JSON.parse(textDecoder.decode(headerBytes));

    let cursor = align8(4 + headerLen);
    const views = [];

    // 先按顺序切出所有视图区间，防止递归遍历顺序与编码顺序不一致时偏移错乱
    // 统计最大 __bin 索引或直接收集所有占位符
    const placeholders = [];
    (function collect(val) {
        if (isBinPlaceholder(val)) {
            placeholders[val.__bin] = val;
            return;
        }
        if (Array.isArray(val)) {
            val.forEach(collect);
        } else if (val !== null && typeof val === 'object') {
            Object.values(val).forEach(collect);
        }
    })(header);

    for (let i = 0; i < placeholders.length; i++) {
        const meta = placeholders[i];
        if (!meta) throw new Error(`Missing binary metadata for chunk ${i}`);
        const Ctor = DTYPE_TO_CTOR[meta.dtype];
        if (!Ctor) throw new Error(`Unknown binary dtype: ${meta.dtype}`);

        cursor = align8(cursor);
        const byteOffset = baseOffset + cursor;
        // 如果宿主传入的 Buffer 起始地址本身没按 8 字节对齐，回退拷贝一次保证安全
        if (byteOffset % Ctor.BYTES_PER_ELEMENT === 0) {
            views[i] = new Ctor(buffer, byteOffset, meta.len);
        } else {
            const byteLen = meta.len * Ctor.BYTES_PER_ELEMENT;
            const copy = buffer.slice(byteOffset, byteOffset + byteLen);
            views[i] = new Ctor(copy);
        }
        cursor += meta.len * Ctor.BYTES_PER_ELEMENT;
    }

    return (function restore(val) {
        if (isBinPlaceholder(val)) {
            return views[val.__bin];
        }
        if (Array.isArray(val)) {
            return val.map(restore);
        }
        if (val !== null && typeof val === 'object') {
            const out = {};
            for (const [k, v] of Object.entries(val)) {
                out[k] = restore(v);
            }
            return out;
        }
        return val;
    })(header);
}
