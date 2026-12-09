plugins {
    id("org.jetbrains.kotlin.jvm") version "1.9.24"
    id("org.jetbrains.intellij") version "1.17.4"
}

group = "dev.graphlume"
version = "1.1.0"

repositories { mavenCentral() }

intellij {
    version.set("2024.1")
    type.set("IC")
}
