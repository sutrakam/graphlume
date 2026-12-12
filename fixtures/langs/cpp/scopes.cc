namespace shop {
namespace detail { int helper(); }

template <typename T>
concept Small = sizeof(T) < 4;

using Price = long;

namespace short_name = detail;
}

namespace shop::io {
}
