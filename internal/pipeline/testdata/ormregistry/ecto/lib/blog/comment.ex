defmodule Blog.Comment do
  use Ecto.Schema

  schema "comments" do
    field(:body, :string)
  end

  def changeset(comment, attrs) do
    comment
  end
end
