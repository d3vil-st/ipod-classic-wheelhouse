# Back to the original SysCfg, keeping the music

This is for an iPod classic whose SysCfg (serial number, FireWire GUID, model,
hardware version) was changed, for example a 2008 120 GB model (MB565) made to
look like a late-2009 one (MC297) to run 2.0.4 or 2.0.5. Putting its own
SysCfg back is easy. Getting Apple's firmware for that model to start again
without erasing the music takes a few more steps, especially when the disk
is larger than 128 GiB. Done once on a 2008 iPod with a 512 GB disk
(2026-12-28). These are expert steps that write raw disk structures: read
every step first and keep the backups until the iPod plays again.

What you need: [freeboot](https://github.com/d3vil-st/ipod-classic-freeboot)'s
SysCfg tool (`tools/syscfg/syscfg.py`, `scripts/build_syscfg.sh`), wInd3x,
WheelHouse, and on Linux `fsck.hfsplus` (hfsplus-tools), `sg_raw`
(sg3_utils) and `ipod-read-sysinfo-extended` (libgpod).

## 1. Back up

- **SysCfg:** with the iPod in DFU mode, `python3 tools/syscfg/syscfg.py read -o sector0.bin`
  (freeboot). Keep the original SysCfg too, the one the iPod came with.
- **The music partition's own files:** everything except `iPod_Control/Music`
  (the iTunesDB, Artwork, Device, Contacts, ...). It is small, and the music
  can be synced again.
- Later, before each raw write below: the partition map and the
  filesystem's metadata (`dd` of the first few hundred MB of the disk).

## 2. Put the original SysCfg back

Build `syscfg-write.dfu`, pack it with `syscfg.py pack --current sector0.bin
--new <original SysCfg>` and send it with `mks5lboot --dfusend` (see
freeboot's README, "SysCfg"). Read it back afterwards: `syscfg.py read` and
`syscfg.py show` should report the original SysCfg.

The firmware that ran under the old identity usually doesn't start any more:
the iPod stays dark. That is expected.

## 3. Restore Apple's firmware for the real model

With the iPod in DFU mode: `wheelhouse restore --dfu --fw 2.0.1` (the
firmware of the real model; WheelHouse's Restore does the same). Apple's
recovery loader now names the real model, for the 2008 iPod `05ac:1245`.

If the disk was set up by a firmware that sees more than 128 GiB (2.0.2
and later, or 1.1.2/2.0.1 with `lba48`), the iPod may then come back in **the
bootloader's own disk mode** and stay there, whatever is flashed. Disk mode
and the running firmware both show up as `05ac:1261`; tell them apart with:

```sh
wheelhouse identify     # "disk mode: the bootloader's own" vs "2.0.1 running"
```

Two things block it:

- **The hidden system MBR.** At the start of the disk, before the firmware
  partition and never shown over USB, a DOS MBR describes the firmware
  partition and the data area. Under the big-disk firmware its data entry
  was made to run to the end of the whole disk. The 1.1.2 and 2.0.1
  bootloaders read the disk with 28-bit LBA, so they see at most 128 GiB.
  They reject a map with an entry past the end of the disk, so they find no
  firmware partition. Then `aupd` (Apple's bootloader updater) never runs,
  NOR keeps what the recovery firmware put there (with its `dfup` file), and
  the bootloader never loads OSOS.
- **The music volume is larger than the disk the firmware shows.** WheelHouse
  warns about it after the restore ("The iPod's firmware shows a 137.2 GB music
  disk, but the HFS+ music volume on it is 512.5 GB") and offers only to
  erase it.

Steps 4 and 5 fix both without erasing anything, if the music fits.

## 4. Fit the music volume to the disk the firmware shows

Only possible when **no allocated block lies past the new end**. That is the
case when the volume was filled from the start and holds less than the
visible disk. HFS+ keeps its data low, so a volume with less than about
137 GB of data usually qualifies. Check it in the volume's allocation file
(the bitmap): every bit from the new end to the old end must be 0, except
the old last block's, which holds the alternate volume header.

On an Apple partition map (Mac-formatted iPod, 4 KiB blocks) with HFS+,
change these fields, every write read back:

| Where | Field | New value |
|---|---|---|
| block 0, driver descriptor | `sbBlkCount` (offset 4) | the disk's blocks as shown now |
| the `Apple_HFS` map entry | `pmPartBlkCnt` (12), `pmDataCnt` (84) | disk blocks − partition start |
| HFS+ volume header (partition + 1024) | `totalBlocks` (44) | partition bytes / HFS+ block size |
| | `freeBlocks` (48) | new `totalBlocks` − allocated blocks |
| bitmap | the new last block's bit | 1 (it holds the alternate header) |
| bitmap | the old last block's bit | 0 |
| new end − 1024 | the alternate volume header | a copy of the new primary one |

A safe order: the new last block's bit, the alternate header at the new end,
the primary header (the commit), the old last block's bit, then the map.
Then `fsck.hfsplus -n -f /dev/sdX2` must report the volume OK. WheelHouse's
check counts the volume as fitting when its end (partition start +
`totalBlocks` × block size) is at most the disk's end.

## 5. Re-create the system MBR at the same firmware partition size

The updater command 0xC6 0x94 rewrites the system MBR for the disk as the
firmware sees it now. Run it in disk mode, **at the size the firmware
partition already has**, so nothing moves. Read that size first: 4 bytes,
little-endian, KiB.

```sh
sg_raw -r 4 /dev/sdX c6 95 00 00 00 00 00 00 00 00 00 00 00 00 00 00
# 196608 KiB = 0x00030000, big-endian in bytes 2-5:
sg_raw /dev/sdX c6 94 00 03 00 00 00 00 00 00 00 00 00 00 00 00
```

It empties the firmware partition's directory and writes its own DOS MBR
over **block 0 of the data area** (on the iPod above, only that 4 KiB block
changed, compared over the first 394 MB). On a Mac-formatted iPod that block
is the partition map's driver descriptor: write it back from the backup,
compare again, and fsck again.

## 6. Flash Apple's firmware again

In disk mode: `wheelhouse restore --fw 2.0.1`. Now the bootloader accepts
the map, `aupd` runs and writes the model's own bootloader and NOR files,
and the firmware starts. `wheelhouse identify` should say "2.0.1 running"
and the volume should mount at the size the firmware shows.

## 7. Songs 0, all the space under "Other"

The iTunesDB's checksum (hash58, DBVersion 3) is keyed on the FireWire
GUID. A database written under the old SysCfg carries the old GUID's
checksum, and the firmware treats it as missing. The tracks are still there:
`gpod-verify` counts them.

- Refresh `iPod_Control/Device/SysInfoExtended` from the iPod itself (it
  still describes the old identity, and libgpod takes the GUID from it):
  `sudo ipod-read-sysinfo-extended /dev/sdX <mountpoint>`.
- Rewrite the checksum for the new GUID. libgpod recomputes it whenever it
  writes the database. On the iPod above, only the 20 bytes at offset 0x58
  were replaced, computed as libgpod's `itdb_hash58.c` does.
- Linux mounts a volume that wasn't cleanly unmounted read-only:
  `fsck.hfsplus -f -y /dev/sdX2` checks it and marks it clean.

## 8. Back to the whole disk (custom firmware with `lba48`)

With custom firmware that has the large-disk fix (`wheelhouse install --fw 2.0.1`
with a profile with `lba48`), the iPod sees the whole disk again. Grow the
volume back with the inverse of step 4. **Leave the system MBR as step 5 made
it.** The bootloader stays 28-bit and would reject it again, and the patched
firmware uses the whole disk anyway. Don't write to a disk above 128 GiB from
button Disk Mode (Select + Play) unless its own large-disk patch is in (see
freeboot's README, "NOR flsh file patch").
