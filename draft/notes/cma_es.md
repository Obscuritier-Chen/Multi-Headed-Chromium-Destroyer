# CMA-ES（协方差矩阵自适应进化策略）

CMA-ES 的核心思想是：每一代从一个**多维正态分布** $\mathcal{N}(m, \sigma^2 C)$ 中采样，然后根据样本的优劣（仅依赖排名，不依赖函数具体数值）来更新分布的**中心 $m$**、**步长 $\sigma$** 和**协方差矩阵 $C$**。

设优化问题维度为 $N$，以下是第 $g$ 代到第 $g+1$ 代的完整算法流程：

---

## 一、 核心状态变量（初始化 $g=0$）

- **分布均值 $m \in \mathbb{R}^N$**：初始猜测解。
- **步长 $\sigma > 0$**：初始搜索半径。
- **协方差矩阵 $C \in \mathbb{R}^{N \times N}$**：初始化为单位矩阵 $I$。
- **两条进化路径（Evolution Paths）**：
  - $p_\sigma = 0 \in \mathbb{R}^N$（用于控制步长 $\sigma$）
  - $p_c = 0 \in \mathbb{R}^N$（用于更新协方差矩阵 $C$）

**常用默认超参数：**

- 种群大小 $\lambda = 4 + \lfloor 3 \ln N \rfloor$，父代数量 $\mu = \lfloor \lambda / 2 \rfloor$。
- 权重 $w_i$：按排名递减的正权重，满足 $\sum_{i=1}^{\mu} w_i = 1$（常用对数递减权重）。
- 有效选择质量 $\mu_{\text{eff}} = \left(\sum_{i=1}^{\mu} w_i^2\right)^{-1}$。

---

## 二、 每代迭代的 5 个步骤

### 1. 采样（Sampling）

对协方差矩阵做特征值分解 $C^{(g)} = B D^2 B^T$（$B$ 为正交特征向量矩阵，$D$ 为特征值平方根的对角阵），生成 $\lambda$ 个候选解：

$$z_k \sim \mathcal{N}(0, I), \quad y_k = B D z_k \sim \mathcal{N}(0, C^{(g)})$$

$$x_k^{(g+1)} = m^{(g)} + \sigma^{(g)} y_k \quad (k = 1, \dots, \lambda)$$

### 2. 评估与排序（Selection）

计算每个 $x_k^{(g+1)}$ 的目标函数值 $f(x_k^{(g+1)})$，按从优到劣排序，记排名第 $i$ 的个体对应的扰动向量为 $y_{i:\lambda}$（即 $x_{i:\lambda} = m^{(g)} + \sigma^{(g)} y_{i:\lambda}$）。

### 3. 更新均值（Recombination）

取最优的前 $\mu$ 个个体，按权重 $w_i$ 加权平均，得到新的分布中心：

$$y_w = \sum_{i=1}^{\mu} w_i y_{i:\lambda}$$

$$m^{(g+1)} = m^{(g)} + \sigma^{(g)} y_w$$

### 4. 步长自适应（CSA, Cumulative Step-size Adaptation）

首先更新共轭进化路径 $p_\sigma$（通过 $C^{-1/2} = B D^{-1} B^T$ 消除坐标系拉伸的影响，使其在各向同性空间中度量）：

$$p_\sigma^{(g+1)} = (1 - c_\sigma) p_\sigma^{(g)} + \sqrt{c_\sigma (2 - c_\sigma) \mu_{\text{eff}}} \, C^{(g)^{-1/2}} y_w$$

然后通过比较 $\|p_\sigma^{(g+1)}\|$ 与标准正态分布向量的期望长度 $\mathbb{E}\|\mathcal{N}(0, I)\|$ 来更新步长：

$$\sigma^{(g+1)} = \sigma^{(g)} \exp\left( \frac{c_\sigma}{d_\sigma} \left( \frac{\|p_\sigma^{(g+1)}\|}{\mathbb{E}\|\mathcal{N}(0, I)\|} - 1 \right) \right)$$

- **直觉**：如果连续几代都在朝同一方向走，向量叠加后 $\|p_\sigma\| > \mathbb{E}\|\mathcal{N}(0, I)\|$，指数大于 1，$\sigma$ **放大**（加速前进）；如果连续几代来回震荡抵消，$\|p_\sigma\|$ 变小，$\sigma$ **缩小**（精细收敛）。

### 5. 协方差矩阵自适应（CMA）

更新用于协方差的进化路径 $p_c$：

$$p_c^{(g+1)} = (1 - c_c) p_c^{(g)} + h_\sigma \sqrt{c_c (2 - c_c) \mu_{\text{eff}}} \, y_w$$

*（其中 $h_\sigma \in \{0, 1\}$ 是停滞指示器：当 $\|p_\sigma\|$ 过大时置 0，防止步长剧烈膨胀时过度拉长 $C$。）*

接着用 **Rank-1 更新**（利用历史路径 $p_c$）和 **Rank-$\mu$ 更新**（利用当前代前 $\mu$ 个样本的分布）共同更新 $C$：

$$C^{(g+1)} = \left(1 - c_1 - c_\mu + c_1 \delta(h_\sigma)\right) C^{(g)} + \underbrace{c_1 \, p_c^{(g+1)} \left(p_c^{(g+1)}\right)^T}_{\text{Rank-1 更新}} + \underbrace{c_\mu \sum_{i=1}^{\mu} w_i \, y_{i:\lambda} y_{i:\lambda}^T}_{\text{Rank-}\mu\text{ 更新}}$$

其中补偿项 $\delta(h_\sigma) = (1 - h_\sigma) c_c (2 - c_c)$（当 $h_\sigma = 1$ 时为 $0$，当 $h_\sigma = 0$ 时补偿尺度衰减）。

- **Rank-1**：捕捉**跨代**的成功移动方向，在狭窄山谷中极其有效。
- **Rank-$\mu$**：捕捉**当前代**最优样本群体的方差形状，在种群较大时能快速估计地形曲率。
