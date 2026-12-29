# Device firmware files: the CCU jpages wire contract

Reference for the CCU-side interface behind the device firmware files on the
Firmware page. The calls are those of the WebUI's own script
(`../OpenCCU-Base/opt/HMServer/pages/AvailableFirmware.ftl:43-266`); the
answers were recorded on 2026-12-29 from an OpenCCU 3.89.16.20261223. godevccu
implements none of these endpoints, so there is no simulator to re-derive them
from. `tests/integration/live_device_firmware_test.go` repeats the round trip
against a real CCU.

The session is Loom's JSON-RPC session, passed as `?sid=`, as for the
[heating groups](./ccu-jpages-groups-reference.md).

| Call | Answer |
|---|---|
| `GET /pages/jpages/devicefirmware` | HTML. One row per file in the table `DeviceListTable`: name, version, minimum CCU version, and `deleteFirmware("<id>","<name>")` on the button. There is no JSON form of the list. |
| `POST /pages/jpages/system/DeviceFirmware/addFirmware`, multipart, one part `file` | The name of a text: `${addDevFirmwareSuccess}`, or `${addDevFirmwareInvalid}`. |
| `POST …/DeviceFirmware/deleteFirmware`, body `{"firmwareID":"313","deviceName":"HmIP-STHD"}` | `{"isSuccessful":true,"errorCode":"","content":"${delDevFirmwareSuccessA} …"}` |
| `POST …/DeviceFirmware/showChangelog`, body `{"firmwareID":"321"}` | The same envelope; `content` is the changelog as `<p>` lines, or `${errorReadChangelog}` for an unknown id, still with `isSuccessful: true`. |

What the answers do not say, and what the code does about it:

- **Deleting an unknown id is never answered.** The request was still open
  after 90 seconds. Loom looks the id up in the list first.
- **A damaged file and one that needs a newer CCU firmware get the same
  refusal.** Loom inspects the archive before it sends it, and compares the
  file's `CCU3FirmwareVersionMin` with the CCU's version after a refusal.
- **An invalid session answers `Invalid Session` with status 200** on the list.
- **Uploading a file the CCU already has succeeds** and replaces it.

After a change the WebUI calls the JSON-RPC method
`Interface.refreshDeployedDeviceFirmwareList` for `BidCos-RF` and `HmIP-RF`
(`AvailableFirmware.ftl:46-70`). Error code 500 means the CCU does not have the
interface. Any other failure means the interface reads the files at its next
start.

## The firmware file

A gzipped tar with `info`, `changelog.txt` and the image (`.efw`, `.eq3` or
`.zip`). `info` holds `key=value` lines: `TypeCode` (the id above), `Name`,
`FirmwareVersion`, `CCUFirmwareVersionMin` and `CCU3FirmwareVersionMin`. The
list shows the last one as the minimum CCU version.

## eQ-3's firmware server

The WebUI's start page compares the devices with an index on eQ-3's server and
links to the files (`../OpenCCU-Base/www/webui/webui.js:26523-26527`,
`:26715-26850` and `:31682-31692`). Loom asks the same two addresses on
`https://ccu3-update.homematic.com`; the answers were recorded on 2026-12-29.

| Call | Answer |
|---|---|
| `GET /firmware/api/firmware/search/DEVICE?product=HM-CCU3&version=<CCU version>` | A script: `homematic.com.setDeviceFirmwareVersions([{"type":"HmIP-SMI55","version":"1.2.4"},…]);` with 245 types for 3.89.16 and 38 for 3.41.1. Without `version` it lists 257. |
| `GET /firmware/download?cmd=download&product=<type>&serial=0` | A redirect to `/firmware/download/?…`, then the `.tgz` with its name in `Content-Disposition`. An unknown type gets status 500 with an HTML page. |

- **Device types are spelled in several ways.** The index has `HmIP-STHD_L9D`
  and `HmIP-HAP-JS1`, the files name themselves `HMIP-HAP-JS1`, and the WebUI
  maps a space in a device's type to the underscore. The HmIP-HAP-B1 takes the
  HmIP-HAP's firmware.
- **BidCos devices report two parts of the version** and are compared on those.
- **The WebUI offers every version that differs; Loom only a newer one.**
