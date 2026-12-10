#include "insta360/projection.hpp"
#include <gtest/gtest.h>
#include <limits>

namespace {
constexpr double pi = std::numbers::pi;

/// 中心及九十度转向必须对应已知全景经纬度。
TEST(Projection, CardinalDirections) {
  const auto center = insta360::project({0, 0, pi / 2, 2}, 0, 0);
  EXPECT_DOUBLE_EQ(center.u, 0.5);
  EXPECT_DOUBLE_EQ(center.v, 0.5);
  EXPECT_NEAR(insta360::project({pi / 2, 0, pi / 2, 2}, 0, 0).u, 0.75, 1e-12);
  EXPECT_NEAR(insta360::project({0, pi / 2, pi / 2, 2}, 0, 0).v, 0, 1e-12);
}

/// 接缝处必须环绕，视口边界必须遵循水平 FOV 和宽高比。
TEST(Projection, SeamAndFieldOfView) {
  EXPECT_NEAR(insta360::project({pi, 0, pi / 2, 2}, 0, 0).u, 0, 1e-12);
  EXPECT_NEAR(insta360::project({0, 0, pi / 2, 2}, 1, 0).u, 0.625, 1e-12);
  EXPECT_NEAR(insta360::project({0, 0, pi / 2, 1}, 0, 1).v, 0.25, 1e-12);
}

/// 无效 FOV、宽高比和非有限输入不能传播到图形采样器。
TEST(Projection, RejectsInvalidInputs) {
  EXPECT_THROW((void)insta360::project({0, 0, pi, 1}, 0, 0), std::invalid_argument);
  EXPECT_THROW((void)insta360::project({0, 0, pi / 2, 0}, 0, 0), std::invalid_argument);
  EXPECT_THROW((void)insta360::project({0, 0, pi / 2, 1}, 2, 0), std::invalid_argument);
  EXPECT_THROW((void)insta360::project({std::numeric_limits<double>::infinity(), 0, pi / 2, 1}, 0, 0), std::invalid_argument);
}
}  // namespace
