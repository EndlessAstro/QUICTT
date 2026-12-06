package com.endlessastro.quictt.vk

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class VkSpecCodecTest {

    @Test
    fun parsesStoredTokenSpec() {
        val spec = VkSpecCodec.parse(VkSpecCodec.tokenJson(VkSpecCodec.STORED_TOKEN))
        assertNotNull(spec)
        assertTrue(spec!!.usesStoredToken)
        assertEquals(VkSpecCodec.STORED_TOKEN, spec.accessToken)
    }

    @Test
    fun ignoresRegularTurnJsonAndPlainUris() {
        assertNull(VkSpecCodec.parse("""{"urls":["turn:203.0.113.10:3478"]}"""))
        assertNull(VkSpecCodec.parse("turn://user:pass@203.0.113.10:3478"))
        assertNull(VkSpecCodec.parse(""))
        assertNull(VkSpecCodec.parse("{"))
    }

    @Test
    fun teamsJsonCarriesNoLinksOrToken() {
        val raw = VkSpecCodec.teamsJson()
        assertEquals("{}", raw)
        // An empty spec means "VK Teams, mint my own call" for the Go core.
        assertNull(VkSpecCodec.parse(raw))
        assertFalse(raw.contains("vk_call_link"))
        assertFalse(raw.contains("vk_call_links"))
        assertFalse(raw.contains("access_token"))
    }

    @Test
    fun callLinkSpecsAreNoLongerParsed() {
        // VK disabled anonymous call joins: the client must never resurrect a
        // call-link spec from stale settings or a QR code.
        assertNull(VkSpecCodec.parse("""{"vk_call_link":"abc123"}"""))
        assertNull(VkSpecCodec.parse("""{"vk_call_links":["hashA","hashB"]}"""))
        assertNull(VkSpecCodec.parse("""{"vk_call_link":"https://vk.com/call/join/abc123"}"""))
    }

    @Test
    fun tokenJsonRoundTrip() {
        val spec = VkSpecCodec.parse(VkSpecCodec.tokenJson("secret-token-value-123456"))
        assertNotNull(spec)
        assertEquals("secret-token-value-123456", spec!!.accessToken)
        assertFalse(spec.usesStoredToken)
    }

    @Test
    fun tokenParserReadsFragmentAndQuery() {
        assertEquals(
            "vk1.a.abcdefghijklmnop",
            VkTokenParser.parse("https://oauth.vk.ru/blank.html#access_token=vk1.a.abcdefghijklmnop&expires_in=0&user_id=1")
        )
        assertEquals(
            "vk1.a.abcdefghijklmnop",
            VkTokenParser.parse("https://example.org/cb?access_token=vk1.a.abcdefghijklmnop&state=x")
        )
    }

    @Test
    fun tokenParserRejectsMissingOrShortTokens() {
        assertNull(VkTokenParser.parse("https://oauth.vk.ru/blank.html#expires_in=0"))
        assertNull(VkTokenParser.parse("https://oauth.vk.ru/blank.html#access_token=short"))
        assertNull(VkTokenParser.parse(""))
        assertNull(VkTokenParser.parse("https://oauth.vk.ru/blank.html#access_token=has space inside token"))
    }
}
