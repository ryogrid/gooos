#!/bin/bash
# scripts/make_usb.sh -- Make a USB stick that boots gooos on a UEFI PC.
#
#   scripts/make_usb.sh image [FILE]   Make a disk image (default
#                                      tmp/gooos-usb.img). Needs no root.
#   scripts/make_usb.sh copy DIR       Copy the boot files to a FAT32 stick
#                                      that is mounted at DIR. Erases nothing.
#   scripts/make_usb.sh write DISK     Make the image and write it to a whole
#                                      USB disk, for example /dev/sdX. ERASES
#                                      THE DISK. Needs root, asks first.
#
# The kernel must be built already (make build). See
# docs/real_machine_usb_boot.md.

set -euo pipefail

cd "$(dirname "$0")/.."

KERNEL=tmp/kernel.bin
WORK=tmp/usb
DEFAULT_IMAGE=tmp/gooos-usb.img
PART_MIB=64                   # large enough for a valid FAT32
MAX_DISK_BYTES=$((256 << 30)) # larger disks are refused by "write"

die() {
    echo "make_usb: $*" >&2
    exit 1
}

usage() {
    sed -n '4,11s/^# \{0,1\}//p' "$0" >&2
    exit 2
}

need() {
    local tool package
    for pair in "$@"; do
        tool=${pair%%:*}
        package=${pair##*:}
        command -v "$tool" >/dev/null || die "$tool not found (Ubuntu package: $package)"
    done
}

# make_files creates the boot files under $WORK.
make_files() {
    need grub-mkstandalone:grub-common grub-file:grub-common
    [ -d /usr/lib/grub/x86_64-efi ] ||
        die "GRUB for UEFI not found (Ubuntu package: grub-efi-amd64-bin)"
    [ -f "$KERNEL" ] || die "$KERNEL not found, run 'make build' first"
    grub-file --is-x86-multiboot2 "$KERNEL" ||
        die "$KERNEL has no Multiboot 2 header, run 'make build' again"

    rm -rf "$WORK"
    mkdir -p "$WORK/EFI/BOOT" "$WORK/boot/gooos"
    # Built into the EFI program: use the partition it was started from, and
    # search for it only if the firmware does not say which one that is.
    cat > "$WORK/early.cfg" <<'EOF'
regexp --set=1:dev '^\(([^)]+)\)' "$cmdpath"
set root=$dev
if [ ! -f /boot/gooos/kernel.bin ]; then
    search --no-floppy --file --set=root /boot/gooos/kernel.bin
fi
configfile /boot/gooos/grub.cfg
EOF
    grub-mkstandalone -O x86_64-efi -o "$WORK/EFI/BOOT/BOOTX64.EFI" \
        --modules="part_gpt part_msdos fat normal configfile regexp search search_fs_file test echo multiboot2 efi_gop" \
        --install-modules="part_gpt part_msdos fat normal configfile regexp search search_fs_file test echo multiboot2 efi_gop videoinfo lsmmap" \
        --locales= --fonts= --themes= \
        "boot/grub/grub.cfg=$WORK/early.cfg"
    rm "$WORK/early.cfg"
    cp grub/usb.cfg "$WORK/boot/gooos/grub.cfg"
    cp "$KERNEL" "$WORK/boot/gooos/kernel.bin"
}

# make_image FILE: GPT disk with one EFI system partition.
make_image() {
    local image=$1 part=$WORK.part
    need sgdisk:gdisk mkfs.vfat:dosfstools mcopy:mtools
    make_files
    rm -f "$part" "$image"
    truncate -s ${PART_MIB}M "$part"
    mkfs.vfat -F 32 -s 1 -n GOOOS "$part" >/dev/null
    mcopy -i "$part" -s "$WORK/EFI" "$WORK/boot" ::
    # 1 MiB in front of the partition, 1 MiB behind it for the backup table.
    truncate -s $((PART_MIB + 2))M "$image"
    sgdisk --new=1:2048:+${PART_MIB}M --typecode=1:EF00 --change-name=1:gooos "$image" >/dev/null
    dd if="$part" of="$image" bs=1M seek=1 conv=notrunc status=none
    rm -f "$part"
    echo "Made $image ($(stat -c%s "$image") bytes)"
}

copy_files() {
    local dir=$1
    [ -d "$dir" ] || die "$dir is not a directory"
    dir=$(cd "$dir" && pwd)
    need findmnt:util-linux
    [ "$(findmnt -n -o TARGET --target "$dir")" = "$dir" ] && [ "$dir" != / ] ||
        die "$dir is not where a drive is mounted"
    local type
    type=$(findmnt -n -o FSTYPE --mountpoint "$dir" | tail -n 1)
    case $type in
    vfat) ;;
    9p | drvfs)
        [ ! -d "$dir/Windows/System32" ] || die "$dir is a Windows system drive"
        echo "$dir is a Windows drive. UEFI needs FAT32: check the file system"
        echo "under Properties of the drive in Explorer."
        ;;
    *) die "$dir has file system '$type', UEFI needs FAT32" ;;
    esac
    if [ -e "$dir/EFI/BOOT/BOOTX64.EFI" ] && [ ! -e "$dir/boot/gooos/kernel.bin" ]; then
        die "$dir already has another EFI/BOOT/BOOTX64.EFI, not replacing it"
    fi
    make_files
    cp -r "$WORK/EFI" "$WORK/boot" "$dir/"
    sync
    for f in EFI/BOOT/BOOTX64.EFI boot/gooos/grub.cfg boot/gooos/kernel.bin; do
        cmp "$WORK/$f" "$dir/$f" || die "$dir/$f was not written correctly"
    done
    echo "Copied the boot files to $dir. Eject the drive before unplugging it."
}

write_disk() {
    local disk=$1
    need lsblk:util-linux
    [ -b "$disk" ] || die "$disk is not a block device"
    disk=$(readlink -f "$disk")

    local type removable transport size mounts
    type=$(lsblk -dnro TYPE "$disk")
    removable=$(lsblk -dnro RM "$disk")
    transport=$(lsblk -dnro TRAN "$disk")
    size=$(lsblk -dnbro SIZE "$disk")
    mounts=$(lsblk -nro MOUNTPOINT "$disk" | sed '/^$/d')
    [ "$type" = disk ] || die "$disk is a $type, give the whole disk"
    [ "$removable" = 1 ] || [ "$transport" = usb ] ||
        die "$disk is neither removable nor a USB disk"
    [ -z "$mounts" ] || die "$disk is in use, unmount it first: $mounts"
    [ "$(lsblk -nro TYPE "$disk" | grep -cvE '^(disk|part)$')" = 0 ] ||
        die "$disk is used by another device (LVM, RAID or encryption)"
    [ "$size" -gt $(((PART_MIB + 2) << 20)) ] || die "$disk is too small"
    [ "$size" -le "$MAX_DISK_BYTES" ] || die "$disk is larger than 256 GiB, refusing"
    [ "$(id -u)" = 0 ] || die "writing to $disk needs root (sudo)"

    make_image "$DEFAULT_IMAGE"
    echo
    lsblk -o NAME,SIZE,VENDOR,MODEL,SERIAL,FSTYPE,LABEL "$disk"
    echo
    echo "EVERYTHING on $disk will be erased."
    local answer
    read -r -p "Type $disk to go on: " answer || die "no answer, nothing written"
    [ "$answer" = "$disk" ] || die "not confirmed, nothing written"

    dd if="$DEFAULT_IMAGE" of="$disk" bs=1M conv=fsync status=none
    cmp -n "$(stat -c%s "$DEFAULT_IMAGE")" "$DEFAULT_IMAGE" "$disk" ||
        die "reading back $disk gives other data, is the stick broken?"
    # Put the backup partition table at the end of the disk.
    sgdisk --move-second-header "$disk" >/dev/null
    sync
    echo "Wrote gooos to $disk. It can be unplugged."
}

case "${1:-}" in
image)
    [ $# -le 2 ] || usage
    make_image "${2:-$DEFAULT_IMAGE}"
    ;;
copy)
    [ $# = 2 ] || usage
    copy_files "$2"
    ;;
write)
    [ $# = 2 ] || usage
    write_disk "$2"
    ;;
*) usage ;;
esac
