cmake_minimum_required(VERSION 3.20)
project(shop LANGUAGES CXX)

include(cmake/Helpers.cmake)
find_package(Threads REQUIRED)

function(shop_add_library name)
  add_library(${name} ${ARGN})
  shop_warnings(${name})
endfunction()

macro(shop_warnings target)
  target_compile_options(${target} PRIVATE -Wall)
endmacro()

shop_add_library(core src/core.cpp)
