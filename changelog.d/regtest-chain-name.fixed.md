`GetLightdInfo` reports `chainName` as `regtest` for a Zakura or Zebra
Regtest node, which reports itself as `test`, once the PQ address probe finds
that the node accepts Regtest PQ addresses. A Regtest wallet checks this name
before it signs. A Regtest node without PQ support is still reported as
`test`.
