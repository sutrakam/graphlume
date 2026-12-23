class WelcomeJob < ApplicationJob
  queue_as :default

  def perform(user_id)
    Mailer.welcome(user_id).deliver_now
  end
end
