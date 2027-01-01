import org.jetbrains.kotlin.gradle.dsl.JvmTarget
import org.jetbrains.kotlin.gradle.targets.native.tasks.KotlinNativeSimulatorTest

plugins {
    kotlin("multiplatform") version "2.5.0"
    kotlin("plugin.serialization") version "2.5.0"
    id("com.android.kotlin.multiplatform.library") version "9.5.3"
}

group = "dev.luminyra"
version = "0.5.0"

kotlin {
    jvm { compilerOptions.jvmTarget = JvmTarget.JVM_17 }
    android {
        namespace = "dev.luminyra.ward"
        compileSdk { version = release(37) { minorApiLevel = 1 } }
        minSdk = 26
        compilerOptions { jvmTarget = JvmTarget.JVM_17 }
        withHostTestBuilder { sourceSetTreeName = "test" }.configure {}
    }
    iosArm64()
    iosSimulatorArm64 {
        // The keychain refuses a program without an identity, as test programs are.
        binaries.getTest("DEBUG").linkerOpts("-sectcreate", "__TEXT", "__entitlements", file("src/iosTest/entitlements.plist").path)
    }

    applyDefaultHierarchyTemplate()

    sourceSets {
        commonMain.dependencies {
            api("io.ktor:ktor-client-core:3.6.3")
            api("org.jetbrains.kotlinx:kotlinx-coroutines-core:1.11.0")
            api("org.jetbrains.kotlinx:kotlinx-serialization-json:1.13.0")
            implementation("org.jetbrains.kotlinx:atomicfu:0.33.0")
        }
        // Shared by the JVM and Android.
        val javaMain = create("javaMain") {
            dependsOn(commonMain.get())
            dependencies { implementation("io.ktor:ktor-client-okhttp:3.6.3") }
        }
        jvmMain { dependsOn(javaMain) }
        androidMain { dependsOn(javaMain) }
        iosMain.dependencies { implementation("io.ktor:ktor-client-darwin:3.6.3") }
        commonTest.dependencies {
            implementation(kotlin("test"))
            implementation("io.ktor:ktor-client-mock:3.6.3")
            implementation("io.ktor:ktor-network:3.6.3")
        }
        getByName("androidHostTest").dependencies { implementation(kotlin("test-junit")) }
    }
}

// The common tests run on the JVM.
tasks.withType<Test>().matching { it.name == "testAndroidHostTest" }.configureEach {
    filter { includeTestsMatching("*KeystoreSessionStoreTest") }
}

// All that runs without Apple hardware.
tasks.register("test") { dependsOn("jvmTest", "testAndroidHostTest", "assemble") }

// -Pios.simulator=name uses a booted simulator, without a window.
providers.gradleProperty("ios.simulator").orNull?.let { simulator ->
    tasks.withType<KotlinNativeSimulatorTest>().configureEach {
        standalone = false
        device = simulator
    }
}
