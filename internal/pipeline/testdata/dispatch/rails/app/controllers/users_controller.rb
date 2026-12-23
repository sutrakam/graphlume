class UsersController < ApplicationController
  def create
    WelcomeJob.perform_later(1)
  end

  def nightly
    Billing::ReportJob.set(wait: 1.hour).perform_later(Date.today)
  end

  def crunch
    HardWorker.perform_async("bob", 5)
  end

  def ambiguous
    ReportJob.perform_later(Date.today)
  end

  def not_a_job
    widget.perform_later(1)
  end
end
