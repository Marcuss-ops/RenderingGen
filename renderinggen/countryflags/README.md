# Runtime country flag atlas

`atlas.v1.json` embeds 252 ISO 3166-1 alpha-2 PNG flags as data URIs. It is
compiled into RenderingGen, so rendering code does not need a network request or
an external image directory.

```go
flag, ok := countryflags.LookupByName("Italy")
// flag.ImageDataURI is a ready-to-render data:image/png;base64,… URI.
```

`LookupByName` resolves English country names and the catalog IDs the map lane
uses, such as `saudi_arabia`. The runtime motion catalog publishes the matching
`map_flag_country_code` for each country map option.

There is no ISO-code lookup and no separate decoded-PNG accessor: nothing in
this repository or in the sibling repositories that build against it used them,
so they were removed instead of parked behind a deadcode allowlist. The atlas
size (252 flags) is a property of `atlas.v1.json`, not of this API.

Source: [FlagCDN](https://flagcdn.com/), 320 px PNG variants.
