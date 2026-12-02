# Bundled subscription templates

The templates in this directory are adapted from third-party projects and
remain under their licenses. Changes are noted at the top of each file
(sing-box JSON has no comments: see below).

| File | Source | License |
| --- | --- | --- |
| mihomo-regions.yaml | https://github.com/Repcz/Tool (mihomo/Client/config.yaml) | MIT, Copyright (c) 2024 Repcz |
| mihomo-full-redirhost.yaml, mihomo-full-fakeip.yaml | https://github.com/powerfullz/override-rules (dist/yamls) | MIT, Copyright (c) 2025 powerfullz |
| singbox.json | https://github.com/Repcz/Tool (example/sing-box.json) | MIT, Copyright (c) 2024 Repcz |
| surge.conf | https://github.com/Repcz/Tool (Surge/Surge.conf) | MIT, Copyright (c) 2024 Repcz |
| loon.conf | https://github.com/Repcz/Tool (Loon/Loon.conf) | MIT, Copyright (c) 2024 Repcz |
| quantumultx.conf | https://github.com/Repcz/Tool (QuantumultX/QuantumultX.conf) | MIT, Copyright (c) 2024 Repcz |

Changes: the placeholder proxy provider and author headers were removed (the
panel writes the nodes), the TUN stack set to `mixed` for older cores, the
Surge `[MTProto]` block removed, the Quantumult X resource parser pointed at
GitHub, and in singbox.json the group tags written in plain letters and
`{all}` added to the Proxy selector.

The rule sets these templates download at run time belong to their authors
and are only referenced by URL.

## MIT License (Repcz/Tool)

Copyright (c) 2024 Repcz

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

## MIT License (powerfullz/override-rules)

Copyright (c) 2025 powerfullz

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
