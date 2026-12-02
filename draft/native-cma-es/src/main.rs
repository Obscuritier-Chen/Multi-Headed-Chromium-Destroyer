pub mod cma_es_core;
pub mod cma_es_state;

use cma_es_state::CmaEsState;
use crossbeam_channel::{unbounded, Receiver, Sender};
use nalgebra::DVector;

fn sphere(x: &DVector<f64>) -> f64 {
    x.norm_squared()
}

/// 环形拓扑的并发岛屿测试：第 i 个岛屿把最优个体发给第 (i+1) % k 个岛屿
fn main() {
    let k = 4; // 岛屿数
    let dim = 10;
    let max_gen = 2000;
    let t_mig = 10;

    // 第 j 个通道的接收端属于岛屿 j，发送端由岛屿 j-1 持有
    let (txs, rxs): (Vec<Sender<(DVector<f64>, f64)>>, Vec<Receiver<(DVector<f64>, f64)>>) =
        (0..k).map(|_| unbounded()).unzip();

    std::thread::scope(|s| {
        for (i, rx) in rxs.into_iter().enumerate() {
            let tx = txs[(i + 1) % k].clone();

            s.spawn(move || {
                let mut island = CmaEsState::new(
                    dim,
                    2.0,
                    DVector::from_element(dim, 3.0),
                    sphere,
                    t_mig,
                    max_gen,
                    tx,
                    rx,
                );

                island.train();
                println!("[island {i}] finished");
            });
        }
    });

    println!("all islands finished");
}
