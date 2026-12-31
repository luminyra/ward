package dev.luminyra.ward

import kotlin.test.*

class KeychainSessionStoreTest {
    @Test fun replacesAndDeletesPerScope() {
        val store = KeychainSessionStore("dev.luminyra.ward.test")
        try {
            assertNull(store.load("a"))
            store.save("a", "one".encodeToByteArray())
            store.save("b", byteArrayOf())
            store.save("a", "two".encodeToByteArray())
            assertEquals("two", store.load("a")?.decodeToString())
            assertEquals(0, store.load("b")?.size)
            assertNull(KeychainSessionStore("dev.luminyra.ward.other").load("a"))
        } finally {
            store.delete("a")
            store.delete("b")
        }
        store.delete("a")
        assertNull(store.load("a"))
    }
}
