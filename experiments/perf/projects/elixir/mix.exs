defmodule Orders.MixProject do
  use Mix.Project

  def project do
    [
      app: :orders,
      version: "0.1.0",
      elixir: ">= 1.15.0",
      aliases: [test: ["cmd npm test", "test"]]
    ]
  end
end
