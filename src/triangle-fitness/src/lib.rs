//! 三角形拟合适应度函数（独立 wasm 模块，纯 C ABI，无 wasm-bindgen 胶水）。
//!
//! # 决策变量
//! 共 `K` 个半透明三角形，每个 10 个实数，按顺序排列：
//! `[x1, y1, x2, y2, x3, y3, r, g, b, a]`
//! 所有分量取值于 [0, 1]：坐标按图像宽高缩放为像素坐标，颜色与透明度直接使用。
//! 越界值裁剪到 [0, 1]，NaN 视为 0。维度 `n = 10 * K`。
//!
//! # 适应度
//! 画布初始为白色不透明，依次把各三角形按 alpha 混合（后画的覆盖先画的），
//! 适应度 = 画布与目标图在 RGB 三通道上的均方误差（越小越好，取值 [0, 1]）。
//! 目标图的 alpha 通道按白底预合成。
//!
//! # 内存约定
//! 所有指针都指向本模块自己的线性内存。调用方先 `alloc` 申请缓冲，写入数据后
//! 再调用对应函数，用完 `dealloc` 释放。`alloc` 可能使线性内存增长，之前取得的
//! `TypedArray` 视图会失效，需要重新创建。
//!
//! # 典型调用顺序
//! ```text
//! n = tri_init(K, W, H)            // 设定三角形数与图像尺寸，返回 n
//! p = alloc(W*H*4)                 // 写入目标图 RGBA8（行优先，自上而下）
//! tri_set_target(p)
//! dealloc(p, W*H*4)
//! x = alloc(lambda*n*8)            // 写入 f64 种群，个体连续排列
//! out = alloc(lambda*8)
//! tri_eval_batch(x, lambda, out)   // out[i] 为第 i 个个体的适应度
//! dealloc(x, lambda*n*8); dealloc(out, lambda*8)
//! ```
//! 返回值约定：`0` 成功，`-1` 尚未调用 `tri_init`。

use std::alloc::{Layout, alloc as raw_alloc, dealloc as raw_dealloc};
use std::cell::RefCell;
use std::slice;

/// 每个三角形的决策变量个数：3 个顶点 × 2 + RGBA
pub const GENES_PER_TRI: usize = 10;

struct Evaluator {
    k: usize,
    w: usize,
    h: usize,
    /// 目标图，RGB 三通道，行优先，长度 w*h*3，取值 [0, 1]
    target: Vec<f32>,
    /// 当前渲染画布，长度 w*h*3
    canvas: Vec<f32>,
}

impl Evaluator {
    fn dim(&self) -> usize {
        self.k * GENES_PER_TRI
    }

    /// 把一个个体渲染到画布（白底，依次 alpha 混合）
    fn render(&mut self, genes: &[f64]) {
        self.canvas.fill(1.0);
        let (w, h) = (self.w, self.h);
        let (fw, fh) = (w as f64, h as f64);

        for g in genes.chunks_exact(GENES_PER_TRI) {
            let p = [
                (clamp01(g[0]) * fw, clamp01(g[1]) * fh),
                (clamp01(g[2]) * fw, clamp01(g[3]) * fh),
                (clamp01(g[4]) * fw, clamp01(g[5]) * fh),
            ];
            let color = [
                clamp01(g[6]) as f32,
                clamp01(g[7]) as f32,
                clamp01(g[8]) as f32,
            ];
            let alpha = clamp01(g[9]) as f32;
            fill_triangle(&mut self.canvas, w, h, &p, color, alpha);
        }
    }

    /// 画布与目标图的均方误差
    fn error(&self) -> f64 {
        let sum: f64 = self
            .canvas
            .iter()
            .zip(&self.target)
            .map(|(a, b)| {
                let d = (*a - *b) as f64;
                d * d
            })
            .sum();
        sum / self.canvas.len() as f64
    }
}

thread_local! {
    static STATE: RefCell<Option<Evaluator>> = const { RefCell::new(None) };
}

fn with_state<R>(f: impl FnOnce(&mut Evaluator) -> R) -> Option<R> {
    STATE.with(|s| s.borrow_mut().as_mut().map(f))
}

fn clamp01(v: f64) -> f64 {
    if v.is_nan() { 0.0 } else { v.clamp(0.0, 1.0) }
}

/// 轴对齐包围盒内逐像素判断中心点是否在三角形内，命中则做 alpha 混合
fn fill_triangle(
    canvas: &mut [f32],
    w: usize,
    h: usize,
    p: &[(f64, f64); 3],
    color: [f32; 3],
    alpha: f32,
) {
    let min_x = p.iter().map(|q| q.0).fold(f64::INFINITY, f64::min);
    let max_x = p.iter().map(|q| q.0).fold(f64::NEG_INFINITY, f64::max);
    let min_y = p.iter().map(|q| q.1).fold(f64::INFINITY, f64::min);
    let max_y = p.iter().map(|q| q.1).fold(f64::NEG_INFINITY, f64::max);

    let x0 = min_x.floor().max(0.0) as usize;
    let x1 = (max_x.ceil().max(0.0) as usize).min(w);
    let y0 = min_y.floor().max(0.0) as usize;
    let y1 = (max_y.ceil().max(0.0) as usize).min(h);
    if x0 >= x1 || y0 >= y1 {
        return;
    }

    // 边函数：点 c 相对有向边 a→b 的叉积
    let edge = |a: (f64, f64), b: (f64, f64), c: (f64, f64)| {
        (b.0 - a.0) * (c.1 - a.1) - (b.1 - a.1) * (c.0 - a.0)
    };

    let keep = 1.0 - alpha;
    for py in y0..y1 {
        let cy = py as f64 + 0.5;
        for px in x0..x1 {
            let c = (px as f64 + 0.5, cy);
            let e0 = edge(p[1], p[2], c);
            let e1 = edge(p[2], p[0], c);
            let e2 = edge(p[0], p[1], c);
            let inside = (e0 >= 0.0 && e1 >= 0.0 && e2 >= 0.0)
                || (e0 <= 0.0 && e1 <= 0.0 && e2 <= 0.0);
            if inside {
                let i = (py * w + px) * 3;
                for ch in 0..3 {
                    canvas[i + ch] = canvas[i + ch] * keep + color[ch] * alpha;
                }
            }
        }
    }
}

// ---------------------------------------------------------------------------
// 导出的 C ABI
// ---------------------------------------------------------------------------

/// 申请 `len` 字节的缓冲（8 字节对齐，可容纳 f64）。失败返回空指针。
#[unsafe(no_mangle)]
pub extern "C" fn alloc(len: u32) -> *mut u8 {
    let len = (len as usize).max(1);
    let layout = match Layout::from_size_align(len, 8) {
        Ok(l) => l,
        Err(_) => return std::ptr::null_mut(),
    };
    // SAFETY: layout 大小非零
    unsafe { raw_alloc(layout) }
}

/// 释放由 `alloc` 申请的缓冲，`len` 必须与申请时一致。
///
/// # Safety
/// `ptr` 必须来自同一模块的 `alloc(len)`，且只能释放一次。
#[unsafe(no_mangle)]
pub unsafe extern "C" fn dealloc(ptr: *mut u8, len: u32) {
    if ptr.is_null() {
        return;
    }
    let len = (len as usize).max(1);
    // SAFETY: 调用方保证 ptr/len 与 alloc 时一致
    unsafe { raw_dealloc(ptr, Layout::from_size_align_unchecked(len, 8)) }
}

/// 设定三角形数 `k` 与图像尺寸 `w × h`，并清空之前的状态。
/// 返回决策变量维度 `n = 10k`；参数非法时返回 0 并卸载已有状态。
#[unsafe(no_mangle)]
pub extern "C" fn tri_init(k: u32, w: u32, h: u32) -> u32 {
    let (k, w, h) = (k as usize, w as usize, h as usize);
    if k == 0 || w == 0 || h == 0 {
        STATE.with(|s| *s.borrow_mut() = None);
        return 0;
    }
    let pixels = w * h;
    let ev = Evaluator {
        k,
        w,
        h,
        target: vec![0.0; pixels * 3],
        canvas: vec![1.0; pixels * 3],
    };
    let dim = ev.dim() as u32;
    STATE.with(|s| *s.borrow_mut() = Some(ev));
    dim
}

/// 决策变量维度 `n`（未初始化时为 0）。
#[unsafe(no_mangle)]
pub extern "C" fn tri_dim() -> u32 {
    with_state(|ev| ev.dim() as u32).unwrap_or(0)
}

/// 读取 `w*h*4` 字节的 RGBA8 目标图（行优先，自上而下），
/// 按白底预合成后保存为 RGB 浮点。
///
/// # Safety
/// `rgba` 必须指向本模块内存中至少 `w*h*4` 字节的有效数据。
#[unsafe(no_mangle)]
pub unsafe extern "C" fn tri_set_target(rgba: *const u8) -> i32 {
    with_state(|ev| {
        let src = unsafe { slice::from_raw_parts(rgba, ev.w * ev.h * 4) };
        for (i, px) in src.chunks_exact(4).enumerate() {
            let a = px[3] as f32 / 255.0;
            for ch in 0..3 {
                ev.target[i * 3 + ch] = (px[ch] as f32 / 255.0) * a + (1.0 - a);
            }
        }
    })
    .map_or(-1, |_| 0)
}

/// 批量评估 `lambda` 个个体。
/// `x` 为 `lambda*n` 个 f64（个体连续排列），适应度写入 `out[0..lambda]`。
///
/// # Safety
/// `x` 需指向至少 `lambda*n` 个 f64，`out` 需指向至少 `lambda` 个 f64，
/// 且两者不得重叠。
#[unsafe(no_mangle)]
pub unsafe extern "C" fn tri_eval_batch(x: *const f64, lambda: u32, out: *mut f64) -> i32 {
    let lambda = lambda as usize;
    with_state(|ev| {
        let n = ev.dim();
        let xs = unsafe { slice::from_raw_parts(x, lambda * n) };
        let fs = unsafe { slice::from_raw_parts_mut(out, lambda) };
        for (i, f) in fs.iter_mut().enumerate() {
            ev.render(&xs[i * n..(i + 1) * n]);
            *f = ev.error();
        }
    })
    .map_or(-1, |_| 0)
}

/// 把单个个体（`n` 个 f64）渲染为 RGBA8 图像写入 `out`（`w*h*4` 字节），用于可视化与调试。
///
/// # Safety
/// `x` 需指向至少 `n` 个 f64，`out` 需指向至少 `w*h*4` 字节。
#[unsafe(no_mangle)]
pub unsafe extern "C" fn tri_render(x: *const f64, out: *mut u8) -> i32 {
    with_state(|ev| {
        let n = ev.dim();
        let genes = unsafe { slice::from_raw_parts(x, n) };
        ev.render(genes);
        let dst = unsafe { slice::from_raw_parts_mut(out, ev.w * ev.h * 4) };
        for (i, px) in dst.chunks_exact_mut(4).enumerate() {
            for ch in 0..3 {
                px[ch] = (ev.canvas[i * 3 + ch] * 255.0).round() as u8;
            }
            px[3] = 255;
        }
    })
    .map_or(-1, |_| 0)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rgba_solid(w: usize, h: usize, rgba: [u8; 4]) -> Vec<u8> {
        rgba.iter().copied().cycle().take(w * h * 4).collect()
    }

    #[test]
    fn transparent_genome_matches_white_target() {
        let (k, w, h) = (3, 8, 8);
        assert_eq!(tri_init(k, w, h), 30);
        let target = rgba_solid(w as usize, h as usize, [255, 255, 255, 255]);
        unsafe { tri_set_target(target.as_ptr()) };
        // 三个三角形全部透明 → 画布仍为白色，与白色目标误差为 0
        let mut x = vec![0.5; 30];
        for t in 0..3 {
            x[t * 10 + 9] = 0.0;
        }
        let mut out = [0.0f64];
        unsafe { tri_eval_batch(x.as_ptr(), 1, out.as_mut_ptr()) };
        assert!(out[0].abs() < 1e-12, "got {}", out[0]);
    }

    #[test]
    fn full_red_triangle_fits_red_target() {
        let (w, h) = (8u32, 8u32);
        tri_init(2, w, h);
        let target = rgba_solid(w as usize, h as usize, [255, 0, 0, 255]);
        unsafe { tri_set_target(target.as_ptr()) };
        // 两个不透明纯红三角形拼成整个单位正方形（共享对角线）
        let genes = [
            0.0, 0.0, 1.0, 0.0, 0.0, 1.0, 1.0, 0.0, 0.0, 1.0, // 下三角
            1.0, 0.0, 1.0, 1.0, 0.0, 1.0, 1.0, 0.0, 0.0, 1.0, // 上三角
        ];
        let mut out = [0.0f64];
        unsafe { tri_eval_batch(genes.as_ptr(), 1, out.as_mut_ptr()) };
        assert!(out[0] < 1e-12, "got {}", out[0]);
    }

    #[test]
    fn uninitialized_returns_error() {
        tri_init(0, 0, 0);
        let x = [0.0f64; 10];
        let mut out = [0.0f64];
        let rc = unsafe { tri_eval_batch(x.as_ptr(), 1, out.as_mut_ptr()) };
        assert_eq!(rc, -1);
    }
}
