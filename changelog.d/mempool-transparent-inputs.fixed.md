`GetMempoolTx` now returns the transparent inputs of each transaction. The
server gave every mempool transaction compact index 0, which also marked it
as a coinbase transaction, so it dropped the inputs. A `TRANSPARENT` request
missed every mempool transaction that had transparent inputs but no
transparent outputs.
