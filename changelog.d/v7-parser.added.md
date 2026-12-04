Lightwalletd parses ZIP 248 v7 transactions in the `zip248-pre765` layout
with the local-network version group ID `0xFFFFFFF7`. It decodes the
effecting data of the transparent, coinbase, Sapling, Orchard and Ironwood
bundles, including the post-quantum (PQ) inputs and outputs at the end of the
transparent bundle (Common PR #774). Compact transactions carry no PQ data. A
v7 coinbase transaction's block height comes from its coinbase bundle.
