// 分阶段计时：cargo run --release --example bench
#[path = "../src/cma_es_core.rs"]
#[allow(dead_code, unused_imports)]
mod cma_es_core;

use cma_es_core::CmaEsCore;
use nalgebra::{DMatrix, DVector, SymmetricEigen};
use std::time::Instant;

fn sphere(x: &DVector<f64>) -> f64 {
    x.norm_squared()
}

fn main() {
    println!("== 每代各阶段耗时（ms/gen，sphere，不含特征分解）==");
    println!("{:>6} {:>4} {:>9} {:>9} {:>9} {:>9} {:>9} {:>9} {:>9}",
        "n", "gen", "gen_ppls", "eval", "select", "upd_m", "upd_sig", "upd_cov", "total");

    for &n in &[100usize, 250, 500, 1000, 2000] {
        let gens = if n >= 1000 { 5 } else { 20 };
        let mut cma = CmaEsCore::new(n, 1.0, DVector::from_element(n, 1.0));
        let mut t = [0.0f64; 6];

        for _ in 0..gens {
            let s = Instant::now(); cma.gen_ppls();            t[0] += s.elapsed().as_secs_f64();
            let s = Instant::now(); cma.eval(sphere);          t[1] += s.elapsed().as_secs_f64();
            let s = Instant::now(); cma.select(None);          t[2] += s.elapsed().as_secs_f64();
            let s = Instant::now(); cma.update_m();            t[3] += s.elapsed().as_secs_f64();
            let s = Instant::now(); cma.update_sigma();        t[4] += s.elapsed().as_secs_f64();
            let s = Instant::now(); cma.update_covar();        t[5] += s.elapsed().as_secs_f64();
        }

        let ms: Vec<f64> = t.iter().map(|x| x / gens as f64 * 1e3).collect();
        println!("{:>6} {:>4} {:>9.3} {:>9.3} {:>9.3} {:>9.3} {:>9.3} {:>9.3} {:>9.3}",
            n, gens, ms[0], ms[1], ms[2], ms[3], ms[4], ms[5], ms.iter().sum::<f64>());
    }

    println!("\n== 一次对称特征分解耗时（随机 SPD 矩阵）==");
    // 注意：必须用真正随机的满秩矩阵，否则特征值高度重复，QR 迭代会提前收敛，结果偏乐观
    let mut rng = rand::rng();
    for &n in &[100usize, 250, 500, 1000, 2000] {
        let a = DMatrix::<f64>::from_fn(n, n, |_, _| rand_distr::Distribution::sample(&rand_distr::StandardNormal, &mut rng));
        let c = &a * a.transpose() / n as f64 + DMatrix::<f64>::identity(n, n);
        let s = Instant::now();
        let _eig = SymmetricEigen::new(c);
        println!("n = {:>5}: {:>10.1} ms", n, s.elapsed().as_secs_f64() * 1e3);
    }
}
