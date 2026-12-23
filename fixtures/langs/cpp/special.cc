// Defaulted and deleted special members are declarations without a body: they
// are not listed, and the constructor with a body is.
class Guard final {
 public:
  Guard() = default;
  explicit Guard(int fd) : fd_(fd) {}
  Guard(Guard&&) = delete;
  Guard(const Guard&) = delete;
  ~Guard() = default;
  void Run() = delete;

 private:
  int fd_ = 0;
};

// An explicit and a partial specialization are definitions of the template
// they specialize, named as it is; a member with a body inside one is listed.
template <typename T> struct Hasher { int Of(const T&) { return 0; } };
template <> struct Hasher<bool> {
  int Of(bool v) { return v ? 1 : 0; }
};
template <typename T> class Hasher<T*> {
 public:
  int Of(T* p) { return p ? 1 : 0; }
};
