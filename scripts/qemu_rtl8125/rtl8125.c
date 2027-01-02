/*
 * rtl8125.c -- Small RTL8125 model for testing the gooos driver in QEMU.
 *
 * QEMU has no RTL8125. This model was written from the same sources as
 * src/rtl8125.go and knows only what that driver does: registers, indirect
 * access to MAC and PHY, one transmit and one receive ring in both
 * descriptor layouts, and a PHY that needs a while to negotiate. It is
 * strict where that costs nothing: locked configuration registers ignore
 * writes, no frame passes while the chip is in out-of-band mode, gated or
 * without a link.
 *
 * It can show that the driver programs its rings as intended. It cannot
 * show that the real chip agrees.
 *
 * Built into QEMU 8.2 by scripts/qemu_rtl8125/build.sh.
 *
 * Properties: xid (0x609, 0x641, 0x681, 0x688, 0x689), stuck-after (the
 * transmitter stops after that many frames until the chip is reset, once).
 */

#include "qemu/osdep.h"
#include "hw/pci/pci_device.h"
#include "hw/qdev-properties.h"
#include "net/net.h"
#include "net/checksum.h"
#include "qemu/module.h"
#include "qemu/timer.h"
#include "qemu/log.h"

#define TYPE_RTL8125 "rtl8125"
OBJECT_DECLARE_SIMPLE_TYPE(RTL8125State, RTL8125)

#define REGS_SIZE 0x10000

struct RTL8125State {
    PCIDevice pci;
    MemoryRegion mmio;
    NICState *nic;
    NICConf conf;
    uint32_t xid;
    uint32_t stuck_after;

    uint8_t regs[REGS_SIZE];
    uint16_t mac_ocp[0x8000];
    uint16_t phy_ocp[0x8000];
    uint32_t tx_index, rx_index;
    uint32_t tx_frames;
    bool stuck, was_stuck;
    bool link;
    QEMUTimer *link_timer;
};

static uint32_t reg32(RTL8125State *s, unsigned a) { return ldl_le_p(s->regs + a); }
static uint16_t reg16(RTL8125State *s, unsigned a) { return lduw_le_p(s->regs + a); }

static void set_phy_status(RTL8125State *s)
{
    uint16_t v = 0;
    if (s->link) {
        v = 0x0003 | ((s->phy_ocp[0xA5D4 >> 1] & 0x80) ? 0x0400 : 0x0010);
    }
    stw_le_p(s->regs + 0x6C, v);
}

static void link_up(void *opaque)
{
    RTL8125State *s = opaque;
    s->link = true;
    set_phy_status(s);
    qemu_flush_queued_packets(qemu_get_queue(s->nic));
}

static bool unlocked(RTL8125State *s) { return (s->regs[0x50] & 0xC0) == 0xC0; }

static bool wide_tx(RTL8125State *s) { return s->mac_ocp[0xEB58 >> 1] & 1; }

/* Layout of receive descriptors: 32 bytes, or 16 on the newer chips if the
 * driver asked for it in both places. */
static bool short_rx(RTL8125State *s)
{
    return s->xid >= 0x681 && !(reg32(s, 0x44) & 0x01000000) && (s->regs[0xD8] & 2);
}

static void transmit(RTL8125State *s)
{
    uint64_t ring = ldq_le_p(s->regs + 0x20);
    unsigned size = wide_tx(s) ? 32 : 16;

    if (!(s->regs[0x37] & 0x04) || s->stuck) {
        return;
    }
    for (int n = 0; n < 1024; n++) {
        dma_addr_t at = ring + s->tx_index * size;
        uint32_t d[4];
        uint8_t buf[2048];
        pci_dma_read(&s->pci, at, d, sizeof(d));
        uint32_t cmd = le32_to_cpu(d[0]);
        if (!(cmd & 0x80000000)) {
            return;
        }
        uint32_t len = cmd & 0x3FFF;
        if ((cmd & 0x30000000) != 0x30000000 || len < 60 || len > 1518) {
            qemu_log("rtl8125: bad transmit descriptor %08x\n", cmd);
            return;
        }
        if (s->stuck_after && !s->was_stuck && s->tx_frames >= s->stuck_after) {
            s->stuck = s->was_stuck = true;
            return;
        }
        pci_dma_read(&s->pci, le64_to_cpu(*(uint64_t *)&d[2]), buf, len);
        if (s->link) {
            qemu_send_packet(qemu_get_queue(s->nic), buf, len);
            s->tx_frames++;
        }
        d[0] = cpu_to_le32(cmd & ~0x80000000);
        pci_dma_write(&s->pci, at, d, 4);
        s->tx_index = (cmd & 0x40000000) ? 0 : s->tx_index + 1;
    }
}

static bool can_receive(NetClientState *nc)
{
    RTL8125State *s = qemu_get_nic_opaque(nc);
    return (s->regs[0x37] & 0x08) && s->link && !(s->regs[0xF2] & 0x08) &&
           !(s->regs[0xD3] & 0x80);
}

static ssize_t receive(NetClientState *nc, const uint8_t *buf, size_t size)
{
    RTL8125State *s = qemu_get_nic_opaque(nc);
    static const uint8_t bcast[6] = { 255, 255, 255, 255, 255, 255 };
    bool brief = short_rx(s);
    unsigned dsize = brief ? 16 : 32;
    uint64_t ring = ldq_le_p(s->regs + 0xE4);
    dma_addr_t at = ring + s->rx_index * dsize;
    uint8_t frame[2048] = { 0 }, d[32];
    uint32_t cfg = reg32(s, 0x44);

    if (!can_receive(nc)) {
        return -1;
    }
    if (!((cfg & 8) && !memcmp(buf, bcast, 6)) &&
        !((cfg & 2) && !memcmp(buf, s->regs, 6)) && !(cfg & 1)) {
        return size;
    }
    pci_dma_read(&s->pci, at, d, dsize);
    uint32_t status = ldl_le_p(d + dsize - 4);
    if (!(status & 0x80000000)) {
        return size; /* no buffer: dropped, as on the wire */
    }
    uint64_t addr = ldq_le_p(d + (brief ? 0 : 16));
    size_t len = MIN(size, sizeof(frame) - 4);
    memcpy(frame, buf, len);
    if (len < 60) {
        len = 60;
    }
    stl_le_p(frame + len, 0xDEADBEEF); /* CRC, unless the chip drops it */
    len += 4;
    if (len > (status & 0x3FFF)) {
        return size;
    }
    pci_dma_write(&s->pci, addr, frame, len);
    uint32_t done = (status & 0x40000000) | len | (brief ? 0x30000000 : 0x03000000);
    memset(d, 0xA5, dsize); /* the chip overwrites the buffer address */
    stl_le_p(d + dsize - 4, status);
    pci_dma_write(&s->pci, at, d, dsize);
    done = cpu_to_le32(done);
    pci_dma_write(&s->pci, at + dsize - 4, &done, 4);
    s->rx_index = (status & 0x40000000) ? 0 : s->rx_index + 1;
    return size;
}

static uint64_t mmio_read(void *opaque, hwaddr a, unsigned size)
{
    RTL8125State *s = opaque;
    uint64_t v = ldn_le_p(s->regs + a, size);

    switch (a) {
    case 0x40:
        v = (v & ~0x7CF00000u) | s->xid << 20;
        break;
    case 0xD2:
        v |= 0x0200; /* shared FIFO ready */
        break;
    case 0xD3:
        v |= 0x30; /* FIFOs empty */
        break;
    case 0xE2:
        v |= 0x0103;
        break;
    }
    return v;
}

static void phy_write(RTL8125State *s, uint16_t reg, uint16_t v)
{
    s->phy_ocp[reg >> 1] = v;
    if (reg == 0xA400 && (v & 0x8000)) {
        s->phy_ocp[reg >> 1] = v & 0x7FFF;
        s->link = false;
        set_phy_status(s);
        timer_mod(s->link_timer, qemu_clock_get_ms(QEMU_CLOCK_VIRTUAL) + 2000);
    }
    if (reg == 0xB820) {
        s->phy_ocp[0xB800 >> 1] = (v & 0x10) ? 0x40 : 0;
    }
}

static void mmio_write(void *opaque, hwaddr a, uint64_t v, unsigned size)
{
    RTL8125State *s = opaque;
    uint16_t reg = (v >> 16 & 0x7FFF) << 1;

    if ((a < 8 || (a >= 0x51 && a <= 0x56)) && !unlocked(s)) {
        qemu_log("rtl8125: write to locked register %#x\n", (unsigned)a);
        return;
    }
    switch (a) {
    case 0x37:
        if (v & 0x10) {
            s->tx_index = s->rx_index = 0;
            s->stuck = false;
            s->regs[0x37] = 0;
            return;
        }
        s->regs[0x37] = v;
        if (v & 0x08) {
            qemu_flush_queued_packets(qemu_get_queue(s->nic));
        }
        return;
    case 0x3C:
        stl_le_p(s->regs + a, reg32(s, a) & ~v);
        return;
    case 0x68: /* CSI: reads end with the busy bit set, writes with it clear */
    case 0x80: /* PCIe PHY: the same */
        stl_le_p(s->regs + a, v ^ 0x80000000);
        return;
    case 0x90:
        transmit(s);
        return;
    case 0xB0:
        if (v & 0x80000000) {
            s->mac_ocp[reg >> 1] = v;
        } else {
            stl_le_p(s->regs + a, v | s->mac_ocp[reg >> 1]);
        }
        return;
    case 0xB8:
        if (v & 0x80000000) {
            phy_write(s, reg, v);
            stl_le_p(s->regs + a, v & 0x7FFFFFFF);
        } else {
            stl_le_p(s->regs + a, v | 0x80000000 | s->phy_ocp[reg >> 1]);
        }
        return;
    }
    stn_le_p(s->regs + a, size, v);
}

static const MemoryRegionOps mmio_ops = {
    .read = mmio_read,
    .write = mmio_write,
    .endianness = DEVICE_LITTLE_ENDIAN,
    .valid = { .min_access_size = 1, .max_access_size = 4 },
    .impl = { .min_access_size = 1, .max_access_size = 4 },
};

static NetClientInfo net_info = {
    .type = NET_CLIENT_DRIVER_NIC,
    .size = sizeof(NICState),
    .can_receive = can_receive,
    .receive = receive,
};

static void rtl8125_realize(PCIDevice *pci, Error **errp)
{
    RTL8125State *s = RTL8125(pci);

    pci->config[PCI_INTERRUPT_PIN] = 1;
    memory_region_init_io(&s->mmio, OBJECT(s), &mmio_ops, s, "rtl8125", REGS_SIZE);
    pci_register_bar(pci, 2, PCI_BASE_ADDRESS_SPACE_MEMORY | PCI_BASE_ADDRESS_MEM_TYPE_64,
                     &s->mmio);
    qemu_macaddr_default_if_unset(&s->conf.macaddr);
    s->nic = qemu_new_nic(&net_info, &s->conf, TYPE_RTL8125, DEVICE(s)->id,
                          &DEVICE(s)->mem_reentrancy_guard, s);
    s->link_timer = timer_new_ms(QEMU_CLOCK_VIRTUAL, link_up, s);

    memcpy(s->regs + 0x19E0, s->conf.macaddr.a, 6);
    s->regs[0xD3] = 0x80;              /* firmware left it out-of-band */
    s->regs[0xF2] = 0x08;
    s->phy_ocp[0xA420 >> 1] = 3;       /* PHY is up */
    s->mac_ocp[0xD42C >> 1] = 0x0100;
}

static void rtl8125_exit(PCIDevice *pci)
{
    RTL8125State *s = RTL8125(pci);
    timer_free(s->link_timer);
    qemu_del_nic(s->nic);
}

static Property rtl8125_properties[] = {
    DEFINE_NIC_PROPERTIES(RTL8125State, conf),
    DEFINE_PROP_UINT32("xid", RTL8125State, xid, 0x688),
    DEFINE_PROP_UINT32("stuck-after", RTL8125State, stuck_after, 0),
    DEFINE_PROP_END_OF_LIST(),
};

static void rtl8125_class_init(ObjectClass *klass, void *data)
{
    DeviceClass *dc = DEVICE_CLASS(klass);
    PCIDeviceClass *k = PCI_DEVICE_CLASS(klass);

    k->realize = rtl8125_realize;
    k->exit = rtl8125_exit;
    k->vendor_id = 0x10EC;
    k->device_id = 0x8125;
    k->revision = 0x0C;
    k->class_id = PCI_CLASS_NETWORK_ETHERNET;
    set_bit(DEVICE_CATEGORY_NETWORK, dc->categories);
    device_class_set_props(dc, rtl8125_properties);
}

static const TypeInfo rtl8125_info = {
    .name = TYPE_RTL8125,
    .parent = TYPE_PCI_DEVICE,
    .instance_size = sizeof(RTL8125State),
    .class_init = rtl8125_class_init,
    .interfaces = (InterfaceInfo[]){ { INTERFACE_CONVENTIONAL_PCI_DEVICE }, {} },
};

static void rtl8125_register(void) { type_register_static(&rtl8125_info); }
type_init(rtl8125_register)
