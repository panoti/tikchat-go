# How TikTok's chat works

What the website does, as far as it is known. Nobody outside TikTok has a description, so each part says how sure we are:

- **copied**: [matrix-tiktok](https://github.com/httpjamesm/matrix-tiktok) does the same, and people use it.
- **noted**: described by others, but we have not seen it work.
- **tried**: we saw it work with this library, in January 2027.

The messages are in [`proto/tiktok/im/v1/im.proto`](../proto/tiktok/im/v1/im.proto). After a change there, run `./generate.sh`.

## Login

The website's cookies are the login. `sessionid` is the account, `ttwid` the browser, and `msToken` changes with almost every
answer. The library says about itself exactly what the browser of the login said.

`https://www.tiktok.com/messages` has a JSON with the account, the device ID (`wid`), the region and the servers of the account. About
one time in three it comes without (copied). Logged out, it leads to `/login`.

**The servers matter**: those of another region answer with an empty list and no error.

## Calls

Every call is a POST with a `Request`, and the answer is a `Response`. `type` is also the number of the field in the body.

| Call | Path | Type | How sure |
|---|---|---|---|
| Chats | `/v2/message/get_by_user_init` | 203 | tried |
| History | `/v1/message/get_by_conversation` | 301 | tried |
| Reload: single messages again | `/v1/message/get` | 2200 | tried |
| Send | `/v1/message/send` | 100 | text tried; replies, photos and videos copied |
| React | `/v1/message/set_property` | 705 | copied |
| Typing | `/v1/client/input_status` | 411 | copied |
| Mark as seen | `/v3/conversation/mark_read` | 604 | copied |
| Delete for oneself | `/v1/message/delete` | 701 | copied; in groups noted |
| Recall | `/v1/message/recall` | 702 | copied; in groups noted |
| Permission to upload | `/v1/media/upload_config` | 2059 | copied |
| Mute, pin | `/v1/conversation/set_setting_info` | 921 | noted |
| Open a chat | `/v2/conversation/create` | 609 | noted |

- There are two lists of chats: people (`inbox` 0) and groups (1). Requests from strangers would be a third (3), which is not read.
- The list of chats comes in pages of about ten. The request says how many to skip, and the answer where the next page starts
  (`next_offset`).
- The history goes back with `next_cursor` of the answer, which is the `index` of its last message. Field 25 of a message looks like a
  cursor too, but going on from there skips messages.
- A chat has an ID (`0:1:<person>:<person>`, or a number for groups) and a *short ID*. All calls want both.
- Send and React need a proof: a token after [RFC 9449](https://www.rfc-editor.org/rfc/rfc9449), signed with a key that is made for
  this one request. The key needs to be known to nobody.
- A message can be refused **inside** an answer that says it is fine: `check_code` and `check_message` in `SendResult`.

## Messages

`content` is a JSON. Its `aweType`, or else the message's `type`, says what it is.

| Number | Kind | How sure |
|---|---|---|
| 0, 700, 703 | Text; 703 is a reply | tried |
| 40 | Shared comment | tried |
| 502 | GIF | copied |
| 800, 810 | Shared video, shared photo post | copied |
| 1802 | Own photo (`scene` is `private_image`) | tried |
| 1803 | Own video (`scene` is `private_video`) | tried |
| 1805 | Sticker | tried |
| 1813 | Voice: an ID and how loud it is over time, no address | tried |
| 100000 and more | Something about the group | noted |
| `type` 50000 and more | For the program, not for people | copied |

Reactions, recalls and "deleted for me" come as messages too, and are recognised by their tags (`s:property_modify`, `s:recall_uid`) or
by `command_type` in the JSON. Each reaction comes twice, as an emoji and as its English name.

Photos are encrypted with AES-256-GCM. The key is in the message; the file is nonce (12 bytes), then the data with its tag.
Over the live connection a photo comes without its addresses; the history has them (tried), and so has Reload (tried).
A video is not encrypted (tried).

A voice message comes without an address, also from the history and from Reload (tried). The address would be where photos have theirs.
The website shows "this type of message is not supported" for it, and a call named `/v1/media/get_urls` (2004) was refused for one with
code 200001 (tried).

## Live connection

`wss://<server>/ws/v2` with the cookie `ttwid`, the device ID and a key made from it. Each frame has one `Response`, often packed with
LZ4: 500 message, 501 seen, 510 typing, 705 reaction. Nothing is sent again after a lost connection.

## Uploads

Three requests to the server in the permission: ask for a place, upload, and say that it is done. The first and last are signed like
requests to Amazon S3 (signature version 4), but without the host. TikTok encrypts photos itself and returns the key.
