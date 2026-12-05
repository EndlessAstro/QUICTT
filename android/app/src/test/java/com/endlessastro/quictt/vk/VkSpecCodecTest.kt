package com.endlessastro.quictt.vk

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class VkSpecCodecTest {

    @Test
    fun parsesCallLinkSpec() {
        val spec = VkSpecCodec.parse("""{"vk_call_link":"https://vk.com/call/join/abc123"}""")
        assertNotNull(spec)
        assertEquals("https://vk.com/call/join/abc123", spec!!.callLink)
        assertEquals("", spec.accessToken)
        assertFalse(spec.usesStoredToken)
    }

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
    fun linkJsonRoundTrip() {
        val encoded = VkSpecCodec.linkJson("  https://vk.ru/call/join/xyz789  ")
        val spec = VkSpecCodec.parse(encoded)
        assertNotNull(spec)
        assertEquals("https://vk.ru/call/join/xyz789", spec!!.callLink)
    }

    @Test
    fun multipleLinksRoundTripAndDeduplicate() {
        val encoded = VkSpecCodec.linkJson(
            "abc123\nhttps://vk.com/call/join/def456, abc123; xyz789"
        )
        val spec = VkSpecCodec.parse(encoded)
        assertNotNull(spec)
        assertEquals(
            listOf("abc123", "https://vk.com/call/join/def456", "xyz789"),
            spec!!.callLinks
        )
    }

    @Test
    fun parsesLegacyArrayAndNewlineForms() {
        val fromArray = VkSpecCodec.parse("""{"vk_call_links":["hashA","hashB"]}""")
        assertEquals(listOf("hashA", "hashB"), fromArray!!.callLinks)

        val fromNewlines = VkSpecCodec.parse("""{"vk_call_link":"hashA\nhashB"}""")
        assertEquals(listOf("hashA", "hashB"), fromNewlines!!.callLinks)

        val merged = VkSpecCodec.parse(
            """{"vk_call_link":"hashA","vk_call_links":["hashB","hashA"]}"""
        )
        assertEquals(listOf("hashA", "hashB"), merged!!.callLinks)
    }

    @Test
    fun teamsSpecRoundTrip() {
        val spec = VkSpecCodec.parse(VkSpecCodec.teamsJson())
        assertNotNull(spec)
        assertTrue(spec!!.isTeams)
        assertEquals(VkSpecCodec.TEAMS, spec.callLink)

        val hashSpec = VkSpecCodec.parse("""{"vk_call_link":"abc123"}""")
        assertFalse(hashSpec!!.isTeams)
    }

    @Test
    fun tokenJsonDoesNotLeakIntoParsedCallLink() {
        val spec = VkSpecCodec.parse(VkSpecCodec.tokenJson("secret-token-value-123456"))
        assertNotNull(spec)
        assertEquals("", spec!!.callLink)
        assertEquals("secret-token-value-123456", spec.accessToken)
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
