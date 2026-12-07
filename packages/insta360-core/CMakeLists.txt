cmake_minimum_required(VERSION 3.20)
project(insta360_core LANGUAGES CXX)

add_library(insta360_core src/stitch.cpp)
target_include_directories(insta360_core PUBLIC include)
target_compile_features(insta360_core PUBLIC cxx_std_20)
target_compile_options(insta360_core PRIVATE -Wall -Wextra -Werror)

option(INSTA360_BUILD_MEDIA_TOOLS "Build FFmpeg-backed offline media export" OFF)
if(INSTA360_BUILD_MEDIA_TOOLS)
  find_package(PkgConfig REQUIRED)
  pkg_check_modules(FFMPEG REQUIRED IMPORTED_TARGET
    libavformat>=60.16.100 libavcodec>=60.31.102 libavutil>=58.29.100 libswscale>=7.5.100)
  add_library(insta360_media src/media.cpp src/mp4_metadata.cpp)
  target_link_libraries(insta360_media PUBLIC insta360_core PRIVATE PkgConfig::FFMPEG)
  target_compile_options(insta360_media PRIVATE -Wall -Wextra -Werror)
  add_executable(insta360-export tools/export.cpp)
  target_link_libraries(insta360-export PRIVATE insta360_media)
endif()

include(CTest)
if(BUILD_TESTING)
  find_package(GTest REQUIRED)
  add_executable(projection_test tests/projection_test.cpp tests/stitch_test.cpp)
  target_link_libraries(projection_test PRIVATE insta360_core GTest::gtest_main)
  target_compile_options(projection_test PRIVATE -Wall -Wextra -Werror)
  include(GoogleTest)
  gtest_discover_tests(projection_test)
  if(INSTA360_BUILD_MEDIA_TOOLS)
    find_program(FFMPEG_CLI ffmpeg REQUIRED)
    find_program(FFPROBE_CLI ffprobe REQUIRED)
    add_test(NAME media_contract COMMAND ${CMAKE_COMMAND}
      -DEXPORT=$<TARGET_FILE:insta360-export> -DFFMPEG=${FFMPEG_CLI}
      -DFFPROBE=${FFPROBE_CLI} -DWORK=${CMAKE_CURRENT_BINARY_DIR}/media-contract
      -P ${CMAKE_CURRENT_SOURCE_DIR}/tests/media_contract.cmake)
  endif()
endif()
