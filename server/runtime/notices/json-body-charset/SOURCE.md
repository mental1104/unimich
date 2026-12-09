# JSON character decoding source

The native Go UTF-16/UTF-32 byte-order heuristics, incomplete-unit behavior, and UTF-7/modified UTF-7 decoding follow iconv-lite 0.7.3 under the included MIT license. The reference files are encodings/utf16.js, encodings/utf32.js and encodings/utf7.js from frozen original API image sha256:ef5e7436f168ec59ea40a5d682bd57d4982b2398373bafacaa38280154870166.

The implementation adds no JavaScript or Node runtime. Public paired-Unicode fixture generation records the source version and image. Isolated UTF-16 code-unit semantics and streaming decoder boundaries remain outside this evidence.
