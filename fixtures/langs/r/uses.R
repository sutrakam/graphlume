source("helpers.R")

center <- function(x) {
  x - mean(x)
}

scaled <- function(x) {
  center(x) / sd(x)
}
