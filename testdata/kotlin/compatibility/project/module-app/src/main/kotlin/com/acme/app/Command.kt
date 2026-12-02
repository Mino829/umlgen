package com.acme.app

sealed interface Command {
    fun execute()
}

data class CreateUserCommand(val name: String) : Command {
    override fun execute() {}
}

object NoopCommand : Command {
    override fun execute() {}
}

typealias Commands = List<Command>
