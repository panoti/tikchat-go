# Third-party code

## matrix-tiktok

What this library knows about TikTok's messages, requests, uploads and proofs comes from
[httpjamesm/matrix-tiktok](https://github.com/httpjamesm/matrix-tiktok), and from
[Dazaike's copy of it](https://github.com/Dazaike/matrix-tiktok), which found the servers of each region, photo posts, GIFs and
ways to treat an account with care. The code is written anew, but `proto/`, `internal/wire`, `internal/upload` and the way
messages are read follow theirs. Voice messages come from the copy of
[fernandomema](https://github.com/fernandomema/matrix-tiktok), and limits and the handling of cookies from the one of
[aminebalti55](https://github.com/aminebalti55/matrix-tiktok). All have the same licence.

```text
MIT License

Copyright (c) 2026 httpjamesm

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
```

## Only facts, no code

How settings are changed, how a chat is opened, and some numbers of message kinds are described by
[TikTok-Gateway](https://github.com/TikTok-Gateway/tiktok-gateway) and LinkTok. Only these facts were used.
