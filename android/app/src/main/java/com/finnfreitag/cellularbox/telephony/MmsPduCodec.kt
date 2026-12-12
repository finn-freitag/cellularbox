package com.finnfreitag.cellularbox.telephony

import java.io.ByteArrayOutputStream

/**
 * Pure-Kotlin OMA MMS 1.2 (WAP-209-MMSEncapsulation + WAP-230-WSP) binary PDU encoder
 * producing standards-compliant `M-Send.req` PDUs for Android's `SmsManager.sendMultimediaMessage`.
 */
object MmsPduCodec {

    data class MmsPart(
        val filename: String,
        val contentType: String,
        val contentId: String,
        val data: ByteArray
    )

    private const val HEADER_MESSAGE_TYPE = 0x8C
    private const val HEADER_TRANSACTION_ID = 0x98
    private const val HEADER_MMS_VERSION = 0x8D
    private const val HEADER_DATE = 0x85
    private const val HEADER_FROM = 0x89
    private const val HEADER_TO = 0x97
    private const val HEADER_SUBJECT = 0x96
    private const val HEADER_CONTENT_TYPE = 0x84

    private const val MESSAGE_TYPE_SEND_REQ = 0x80
    private const val MMS_VERSION_1_2 = 0x92 // (1 << 4 | 2) | 0x80
    private const val FROM_INSERT_ADDRESS_TOKEN = 0x81
    private const val CHARSET_UTF8 = 0xEA // 106 | 0x80

    // WSP well-known media type: application/vnd.wap.multipart.related (0x33 | 0x80)
    private const val WSP_MULTIPART_RELATED = 0xB3
    private const val WSP_PARAM_CHARSET = 0x81
    private const val WSP_PARAM_NAME = 0x85
    private const val WSP_PARAM_TYPE = 0x89
    private const val WSP_PARAM_START = 0x8A

    // WSP part headers
    private const val PART_HEADER_CONTENT_LOCATION = 0x8E
    private const val PART_HEADER_CONTENT_ID = 0xC0

    fun encodeSendReq(
        transactionId: String,
        toNumbers: List<String>,
        subject: String,
        textBody: String,
        attachments: List<MmsPart>,
        epochSeconds: Long = System.currentTimeMillis() / 1000L
    ): ByteArray {
        require(toNumbers.isNotEmpty()) { "At least one recipient phone number is required" }

        val out = ByteArrayOutputStream()

        // 1. X-Mms-Message-Type: m-send-req
        out.write(HEADER_MESSAGE_TYPE)
        out.write(MESSAGE_TYPE_SEND_REQ)

        // 2. X-Mms-Transaction-ID
        out.write(HEADER_TRANSACTION_ID)
        writeTextString(out, transactionId)

        // 3. X-Mms-MMS-Version: 1.2
        out.write(HEADER_MMS_VERSION)
        out.write(MMS_VERSION_1_2)

        // 4. Date (Long-integer)
        out.write(HEADER_DATE)
        writeLongInteger(out, epochSeconds)

        // 5. From: Insert-address-token (carrier MMSC fills SIM MSISDN automatically)
        out.write(HEADER_FROM)
        writeValueLength(out, 1)
        out.write(FROM_INSERT_ADDRESS_TOKEN)

        // 6. To: <number>/TYPE=PLMN
        for (rawRecipient in toNumbers) {
            val cleaned = rawRecipient.trim()
            if (cleaned.isEmpty()) continue
            val addr = if (cleaned.contains("@") || cleaned.contains("/TYPE=")) {
                cleaned
            } else {
                "$cleaned/TYPE=PLMN"
            }
            out.write(HEADER_TO)
            writeEncodedString(out, addr)
        }

        // 7. Optional Subject (UTF-8 encoded-string-value)
        if (subject.isNotBlank()) {
            out.write(HEADER_SUBJECT)
            writeUtf8EncodedString(out, subject.trim())
        }

        // 8. Build SMIL + content parts list
        val allParts = ArrayList<MmsPart>()
        val smilXml = buildSmil(textBody.isNotEmpty(), attachments)
        allParts.add(
            MmsPart(
                filename = "smil.xml",
                contentType = "application/smil",
                contentId = "smil",
                data = smilXml.toByteArray(Charsets.UTF_8)
            )
        )
        if (textBody.isNotEmpty()) {
            allParts.add(
                MmsPart(
                    filename = "text_0.txt",
                    contentType = "text/plain",
                    contentId = "text_0",
                    data = textBody.toByteArray(Charsets.UTF_8)
                )
            )
        }
        allParts.addAll(attachments)

        // 9. Content-Type MUST be the last header in M-Send.req:
        // application/vnd.wap.multipart.related; type="application/smil"; start="<smil>"
        out.write(HEADER_CONTENT_TYPE)
        val ctParams = ByteArrayOutputStream().apply {
            write(WSP_MULTIPART_RELATED)
            write(WSP_PARAM_TYPE)
            writeTextString(this, "application/smil")
            write(WSP_PARAM_START)
            writeTextString(this, "<smil>")
        }.toByteArray()
        writeValueLength(out, ctParams.size)
        out.write(ctParams)

        // 10. WSP Multipart Body: nEntries (uintvar) + [HeadersLen, DataLen, Headers, Data]*
        writeUintvar(out, allParts.size)
        for (part in allParts) {
            val partHeaders = encodePartHeaders(part)
            writeUintvar(out, partHeaders.size)
            writeUintvar(out, part.data.size)
            out.write(partHeaders)
            out.write(part.data)
        }

        return out.toByteArray()
    }

    private fun encodePartHeaders(part: MmsPart): ByteArray {
        val h = ByteArrayOutputStream()

        // Part Content-Type value (first item in WSP multipart entry headers)
        val ctBody = ByteArrayOutputStream().apply {
            val cleanMime = part.contentType.substringBefore(';').trim().lowercase()
                .ifEmpty { "application/octet-stream" }
            writeTextString(this, cleanMime)
            if (cleanMime.startsWith("text/") || cleanMime == "application/smil") {
                write(WSP_PARAM_CHARSET)
                write(CHARSET_UTF8)
            }
            val safeName = sanitizeAsciiFilename(part.filename)
            write(WSP_PARAM_NAME)
            writeTextString(this, safeName)
        }.toByteArray()
        writeValueLength(h, ctBody.size)
        h.write(ctBody)

        // Content-ID: Quoted-string (0x22 "<cid>" \0) per WAP-230-WSP
        val cid = part.contentId.trim('<', '>')
        h.write(PART_HEADER_CONTENT_ID)
        h.write(0x22) // '"'
        h.write("<$cid>".toByteArray(Charsets.US_ASCII))
        h.write(0x00)

        // Content-Location
        val loc = sanitizeAsciiFilename(part.filename)
        h.write(PART_HEADER_CONTENT_LOCATION)
        writeTextString(h, loc)

        return h.toByteArray()
    }

    private fun buildSmil(hasText: Boolean, attachments: List<MmsPart>): String {
        val sb = StringBuilder()
        sb.append("""<smil><head><layout><root-layout width="320px" height="480px"/>""")
        sb.append("""<region id="Image" left="0" top="0" width="320px" height="320px" fit="meet"/>""")
        sb.append("""<region id="Text" left="0" top="320px" width="320px" height="160px" fit="meet"/>""")
        sb.append("""</layout></head><body><par dur="5000ms">""")
        for (att in attachments) {
            val loc = sanitizeAsciiFilename(att.filename)
            val mime = att.contentType.lowercase()
            when {
                mime.startsWith("image/") -> sb.append("""<img src="$loc" region="Image"/>""")
                mime.startsWith("audio/") -> sb.append("""<audio src="$loc"/>""")
                mime.startsWith("video/") -> sb.append("""<video src="$loc" region="Image"/>""")
                else -> sb.append("""<ref src="$loc"/>""")
            }
        }
        if (hasText) {
            sb.append("""<text src="text_0.txt" region="Text"/>""")
        }
        sb.append("""</par></body></smil>""")
        return sb.toString()
    }

    private fun sanitizeAsciiFilename(name: String): String {
        val filtered = name.map { ch ->
            if (ch in 'a'..'z' || ch in 'A'..'Z' || ch in '0'..'9' || ch == '.' || ch == '_' || ch == '-') ch else '_'
        }.joinToString("")
        return filtered.ifBlank { "part.bin" }
    }

    internal fun writeUintvar(out: ByteArrayOutputStream, value: Int) {
        require(value >= 0) { "uintvar must be non-negative" }
        val chunks = IntArray(5)
        var n = value
        var count = 0
        do {
            chunks[count++] = n and 0x7F
            n = n ushr 7
        } while (n > 0)
        for (i in count - 1 downTo 1) {
            out.write(chunks[i] or 0x80)
        }
        out.write(chunks[0])
    }

    private fun writeValueLength(out: ByteArrayOutputStream, length: Int) {
        if (length < 31) {
            out.write(length)
        } else {
            out.write(31) // Length-quote
            writeUintvar(out, length)
        }
    }

    private fun writeLongInteger(out: ByteArrayOutputStream, value: Long) {
        var tmp = value
        val bytes = ByteArray(8)
        var len = 0
        do {
            bytes[7 - len] = (tmp and 0xFF).toByte()
            tmp = tmp ushr 8
            len++
        } while (tmp != 0L && len < 8)
        out.write(len)
        out.write(bytes, 8 - len, len)
    }

    private fun writeTextString(out: ByteArrayOutputStream, ascii: String) {
        val bytes = ascii.toByteArray(Charsets.US_ASCII)
        if (bytes.isNotEmpty() && (bytes[0].toInt() and 0xFF) >= 0x80) {
            out.write(0x7F)
        }
        out.write(bytes)
        out.write(0x00)
    }

    private fun writeEncodedString(out: ByteArrayOutputStream, s: String) {
        val isAscii = s.all { it.code in 0x20..0x7E }
        if (isAscii) {
            writeTextString(out, s)
        } else {
            writeUtf8EncodedString(out, s)
        }
    }

    private fun writeUtf8EncodedString(out: ByteArrayOutputStream, s: String) {
        val utf8 = s.toByteArray(Charsets.UTF_8)
        // Value-length + Char-set (0xEA) + Text-string + NUL
        val inner = ByteArrayOutputStream(utf8.size + 3).apply {
            write(CHARSET_UTF8)
            if (utf8.isNotEmpty() && (utf8[0].toInt() and 0xFF) >= 0x80) {
                write(0x7F)
            }
            write(utf8)
            write(0x00)
        }.toByteArray()
        writeValueLength(out, inner.size)
        out.write(inner)
    }
}
