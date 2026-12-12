package com.finnfreitag.cellularbox

import com.finnfreitag.cellularbox.telephony.MmsPduCodec
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayOutputStream

class MmsPduCodecTest {

    @Test
    fun testUintvarEncoding() {
        val s1 = ByteArrayOutputStream().also { MmsPduCodec.writeUintvar(it, 127) }.toByteArray()
        assertEquals(1, s1.size)
        assertEquals(0x7F, s1[0].toInt() and 0xFF)

        val s2 = ByteArrayOutputStream().also { MmsPduCodec.writeUintvar(it, 128) }.toByteArray()
        assertEquals(2, s2.size)
        assertEquals(0x81, s2[0].toInt() and 0xFF)
        assertEquals(0x00, s2[1].toInt() and 0xFF)
    }

    @Test
    fun testEncodeSendReqWithTextAndImage() {
        val imgBytes = byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xE0.toByte(), 1, 2, 3, 4)
        val pdu = MmsPduCodec.encodeSendReq(
            transactionId = "cb-tx-001",
            toNumbers = listOf("+491701234567"),
            subject = "Grüße aus CellularBox",
            textBody = "Hello MMS World!",
            attachments = listOf(
                MmsPduCodec.MmsPart(
                    filename = "photo.jpg",
                    contentType = "image/jpeg",
                    contentId = "att_0",
                    data = imgBytes
                )
            ),
            epochSeconds = 1_765_000_000L
        )

        // Starts with X-Mms-Message-Type (0x8C) = m-send-req (0x80)
        assertEquals(0x8C, pdu[0].toInt() and 0xFF)
        assertEquals(0x80, pdu[1].toInt() and 0xFF)

        val asciiView = String(pdu, Charsets.ISO_8859_1)
        assertTrue(asciiView.contains("cb-tx-001"))
        assertTrue(asciiView.contains("+491701234567/TYPE=PLMN"))
        assertTrue(asciiView.contains("application/smil"))
        assertTrue(asciiView.contains("<img src=\"photo.jpg\""))
        assertTrue(asciiView.contains("Hello MMS World!"))
    }
}
