#include "ctx.h"

namespace gpu {
class Ctx {
 public:
  Ctx(int n);
  void run();
  int size() { return n_; }

 private:
  int n_;
};

template <typename T>
__host__ __device__ T maxv(T a, T b) { return a > b ? a : b; }

Ctx::Ctx(int n) : n_(n) {}

void Ctx::run() {
  int m = maxv<int>(1, 2);
  detail::warm();
}
}  // namespace gpu

int *gpu::Ctx::data() { return 0; }

__global__ void gpu::Ctx::kernel(float *out) { out[0] = 1; }
